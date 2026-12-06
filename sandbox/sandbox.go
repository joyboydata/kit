// Package sandbox runs one app shape in isolation for end-to-end tests.
//
// Single surface: the app, the state resource, and the world resource
// share one localhost port. There is no second mux and no subdomain
// routing; FakeBase aliases BaseURL for callers that still drive fakes
// over HTTP.
//
// The harness serves a Mount (always a rest.App) and owns the run
// around it: seeds populate starting states, DumpStateFn snapshots the
// current one for GET /_control/state, fakes are in-process Externals
// behind GET /_control/world, and background starters run until Close.
// State itself lives outside: stores are created, reset, and closed by
// the caller (CreateStateDirs provisions throwaway buckets for the common
// filesystem shape), and every seed starts by resetting them —
// reseed reruns seeds, it never wipes anything itself.
//
// Domain trap: apps that dispatch on Host (subdomain routers) serve the
// wrong shape on a bare 127.0.0.1 URL. A webhook fire must dial the
// mount address yet set req.Host explicitly to the app-facing host;
// External.Fire receives that host verbatim for exactly this reason,
// and Env.WebClient preserves Host while dialing the mount port.
//
// Raw escape hatch: Mount.Extra runs on the same echo instance as the
// app, so anything Resources cannot declare — e.Any("/*") file serving,
// Host-dispatched subdomains, extra methods — lives there. Extra IS the
// hatch on purpose: a second raw slot would duplicate it with no extra
// power. Resources stay the typed home for app URLs; Extra is the raw
// one beside them.
//
// Host mapping: the mount is single-port, so a fire cannot infer the
// app-facing host from the dial address (the trap above). Mount.Host
// names the host the app would see in production; an empty fire host
// falls back to it, and an explicit per-fire host overrides it.
//
// Behavior control: there is no Fakes mux. World behavior goes through
// External methods (Set/Fire/Reset over the world routes) and app pages
// plus action endpoints through Extra — e.g. a checkout GET plus an
// activate POST that drives Set+Fire. A behavior neither can express is
// a deliberate contract gap: add the minimal slot and say so loudly.
//
// Identity: one fixture identity per run. Reseed swaps the identity
// through seeds the way fixtures do, and a fresh harness is a cheap full
// reset. There is no As scoping because the stores are shared
// in-process — a scoped handle would fake an isolation the harness does
// not enforce.
package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/joyboydata/kit/hxecho/rest"
)

// Dirs are the throwaway buckets for one run: database, live apps,
// and fork worktrees.
type Dirs struct {
	Data  string
	Apps  string
	Forks string
}

// CreateStateDirs provisions one fresh temp root shaped like the app's
// data layout — Data for the database, Apps for live files, Forks for
// build worktrees — and returns it as Dirs plus its cleanup. Call
// cleanup (usually deferred) to remove the whole root: no residue
// survives the run, and parallel runs can never share state because
// each call mints its own root.
//
// Use it when stores live on the filesystem (bbolt, worktrees) and
// must die with the run. Skip it when state lives elsewhere —
// in-memory maps, an external service — and manage that lifetime
// yourself; Start never requires Dirs.
func CreateStateDirs() (Dirs, func(), error) {
	root, err := os.MkdirTemp("", "sandbox-*")
	if err != nil {
		return Dirs{}, nil, err
	}
	dirs := Dirs{
		Data:  filepath.Join(root, "data"),
		Apps:  filepath.Join(root, "apps"),
		Forks: filepath.Join(root, "forks"),
	}
	for _, d := range []string{dirs.Data, dirs.Apps, dirs.Forks} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			_ = os.RemoveAll(root)
			return Dirs{}, nil, err
		}
	}
	return dirs, func() { _ = os.RemoveAll(root) }, nil
}

// Mount is one app shape on one port. Extra is the raw-handler escape
// hatch beside Resources: it runs on the mount instance, so it can add
// e.Any routes, Host-dispatched subdomains, or methods Resources cannot
// declare. Nil means the pure flow.
type Mount struct {
	App rest.App
	// Host is the app-facing host synthesized for fires that omit one
	// (e.g. "app.<rootDomain>"). The app overrides the default by
	// setting it; an explicit per-fire host always wins.
	Host  string
	Extra func(e *echo.Echo)
}

// External is one fake service behind the world resource. State reports
// for GET, Set applies a PUT body, Fire dials the app with req.Host set
// to the given host (never the dial address), Reset restores defaults
// so reseed wipes under running services.
type External interface {
	Name() string
	State() any
	Set(state map[string]any) error
	Fire(host string) error
	Reset()
}

// Option configures a run. Only the Mount is required; everything
// else has a zero-value default (no seeds, no dump, no externals,
// no background starters).
type Option func(*options)

type options struct {
	seeds      map[string]func(ctx context.Context) error
	def        string
	dumpState  func() any
	externals  []External
	background []func(ctx context.Context) error
}

// WithSeeds sets the named starting states plus the default applied at
// boot. The default lives here so it can never name a missing seed.
// Every seed starts by resetting its stores — reseed reruns seeds, it
// never wipes anything itself.
func WithSeeds(seeds map[string]func(ctx context.Context) error, def string) Option {
	return func(o *options) { o.seeds = seeds; o.def = def }
}

// WithDumpStateFn snapshots the current state for GET /_control/state
// (nil renders null). One function: it reads whatever the seeds left,
// so the shape stays fixed while contents vary per scenario.
func WithDumpStateFn(fn func() any) Option {
	return func(o *options) { o.dumpState = fn }
}

// WithExternals registers fake services behind /_control/world.
// Each external resets on reseed so wipes land under running services.
func WithExternals(ext ...External) Option {
	return func(o *options) { o.externals = ext }
}

// WithBackground runs starters after the default seed and stops them
// on Close. Starters must tolerate reseed wiping the buckets
// underneath them.
func WithBackground(bg ...func(ctx context.Context) error) Option {
	return func(o *options) { o.background = bg }
}

// Env is the live run. WebClient carries a jar and dials 127.0.0.1 for
// any hostname, preserving Host so tests skip DNS while the real stack
// still runs. Seed hits the control plane over HTTP like any
// out-of-process driver would.
type Env struct {
	BaseURL  string
	FakeBase string

	WebClient func() *http.Client
	Seed      func(scenario string) error
	Close     func()
}

// Start boots the mount in-process on an ephemeral port and serves
// it until Close. State lives outside: the caller creates, resets, and
// closes its stores (CreateStateDirs provisions throwaway buckets for the common
// filesystem shape); Start only registers, seeds, and serves.
func Start(mount Mount, opts ...Option) (*Env, error) {
	var cfg options
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.def != "" {
		if _, ok := cfg.seeds[cfg.def]; !ok {
			return nil, fmt.Errorf("sandbox: default seed %q not in seeds", cfg.def)
		}
	}

	h := &harness{
		externals: cfg.externals,
		mount:     mount,
		seeds:     cfg.seeds,
		dumpState: cfg.dumpState,
	}

	e := echo.New()
	if err := h.mount.App.Register(e); err != nil {
		return nil, err
	}
	e.GET("/_control/state", h.serveGetState)
	e.PUT("/_control/state", h.servePutState)
	e.POST("/_control/seed", h.servePostSeed)
	e.GET("/_control/scenarios", h.serveScenarios)
	e.GET("/_control/world", h.serveGetWorld)
	e.GET("/_control/world/:name", h.serveGetWorldOne)
	e.PUT("/_control/world/:name", h.servePutWorldOne)
	e.POST("/_control/world/:name/fire", h.servePostFireOne)
	if h.mount.Extra != nil {
		h.mount.Extra(e)
	}

	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	h.srv = &http.Server{Handler: e}

	if cfg.def != "" {
		if err := h.reseed(cfg.def); err != nil {
			_ = ln.Close()
			h.shutdown(context.Background())
			return nil, err
		}
	}

	_, port, _ := net.SplitHostPort(ln.Addr().String())
	baseURL := "http://127.0.0.1:" + port

	runCtx, stop := context.WithCancel(context.Background())
	h.stop = stop
	for _, bg := range cfg.background {
		if bg == nil {
			continue
		}
		h.bg.Add(1)
		go func(fn func(context.Context) error) {
			defer h.bg.Done()
			if err := fn(runCtx); err != nil {
				stop()
			}
		}(bg)
	}

	go func() { _ = h.srv.Serve(ln) }()

	var once sync.Once
	env := &Env{BaseURL: baseURL, FakeBase: baseURL}
	env.WebClient = func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{
			Jar: jar,
			Transport: &http.Transport{
				Proxy: nil,
				DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
					host, _, err := net.SplitHostPort(addr)
					if err != nil {
						return (&net.Dialer{}).DialContext(ctx, network, addr)
					}
					if ip := net.ParseIP(host); ip != nil {
						return (&net.Dialer{}).DialContext(ctx, network, addr)
					}
					// Host survives; only the dial target is rewritten.
					return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
				},
			},
		}
	}
	env.Seed = func(scenario string) error {
		body, _ := json.Marshal(map[string]string{"scenario": scenario})
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPut, baseURL+"/_control/state", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		client := env.WebClient()
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			var msg map[string]string
			_ = json.NewDecoder(resp.Body).Decode(&msg)
			return fmt.Errorf("sandbox: seed %q: %s", scenario, msg["error"])
		}
		return nil
	}
	env.Close = func() {
		once.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			h.shutdown(ctx)
		})
	}
	return env, nil
}

// Run boots the run and blocks until a signal tears it down.
func Run(mount Mount, opts ...Option) error {
	env, err := Start(mount, opts...)
	if err != nil {
		return err
	}
	defer env.Close()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	return nil
}

// harness owns the mutable run state; only reseed mutates scenario.
// mount/seeds/describeFn are the effective values from Source.resolve
// before Register. The handle opens once and closes once; reseed never
// touches it.
type harness struct {
	mu        sync.Mutex
	externals []External
	mount     Mount
	seeds     map[string]func(ctx context.Context) error
	dumpState func() any
	scenario  string

	srv  *http.Server
	stop context.CancelFunc
	bg   sync.WaitGroup
}

// reseed resets externals and runs the scenario. Empty means run
// nothing. Seeds reset their own stores first — reseed reruns seeds,
// it never wipes anything itself.
func (h *harness) reseed(scenario string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	seed, ok := h.seeds[scenario]
	if scenario != "" && !ok {
		return fmt.Errorf("sandbox: unknown scenario %q", scenario)
	}
	for _, ext := range h.externals {
		if ext != nil {
			ext.Reset()
		}
	}
	if seed != nil {
		if err := seed(context.Background()); err != nil {
			return err
		}
	}
	h.scenario = scenario
	return nil
}

func (h *harness) describe() any {
	if h.dumpState == nil {
		return nil
	}
	return h.dumpState()
}

func (h *harness) report() map[string]any {
	return map[string]any{"scenario": h.scenario, "state": h.describe()}
}

func (h *harness) lookup(name string) External {
	for _, ext := range h.externals {
		if ext != nil && ext.Name() == name {
			return ext
		}
	}
	return nil
}

func (h *harness) serveGetState(c *echo.Context) error {
	return c.JSON(http.StatusOK, h.describe())
}

func (h *harness) servePutState(c *echo.Context) error {
	var req struct {
		Scenario string `json:"scenario"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if err := h.reseed(req.Scenario); err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, h.report())
}

// servePostSeed is the compat alias for PUT /_control/state.
func (h *harness) servePostSeed(c *echo.Context) error {
	scenario := c.QueryParam("scenario")
	if scenario == "" {
		var req struct {
			Scenario string `json:"scenario"`
		}
		if err := c.Bind(&req); err == nil {
			scenario = req.Scenario
		}
	}
	if err := h.reseed(scenario); err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, h.report())
}

func (h *harness) serveScenarios(c *echo.Context) error {
	out := []string{}
	for name := range h.seeds {
		out = append(out, name)
	}
	sort.Strings(out)
	return c.JSON(http.StatusOK, map[string]any{"scenarios": out})
}

func (h *harness) serveGetWorld(c *echo.Context) error {
	out := map[string]any{}
	for _, ext := range h.externals {
		if ext != nil {
			out[ext.Name()] = ext.State()
		}
	}
	return c.JSON(http.StatusOK, out)
}

func (h *harness) serveGetWorldOne(c *echo.Context) error {
	ext := h.lookup(c.Param("name"))
	if ext == nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "sandbox: unknown external"})
	}
	return c.JSON(http.StatusOK, ext.State())
}

func (h *harness) servePutWorldOne(c *echo.Context) error {
	ext := h.lookup(c.Param("name"))
	if ext == nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "sandbox: unknown external"})
	}
	var state map[string]any
	if err := c.Bind(&state); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if err := ext.Set(state); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, ext.State())
}

func (h *harness) servePostFireOne(c *echo.Context) error {
	ext := h.lookup(c.Param("name"))
	if ext == nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "sandbox: unknown external"})
	}
	host := c.QueryParam("host")
	if host == "" {
		var req struct {
			Host string `json:"host"`
		}
		if err := c.Bind(&req); err == nil {
			host = req.Host
		}
	}
	// Single-port mount, so the dial address never names the app-facing
	// host (domain trap): fall back to the Mount derivation before the
	// raw request host.
	if host == "" {
		host = h.mount.Host
	}
	if host == "" {
		host = c.Request().Host
	}
	if err := ext.Fire(host); err != nil {
		return c.JSON(http.StatusBadGateway, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]string{"fired": ext.Name(), "host": host})
}

func (h *harness) shutdown(ctx context.Context) {
	if h.stop != nil {
		h.stop()
	}
	wait := make(chan struct{})
	go func() { h.bg.Wait(); close(wait) }()
	select {
	case <-wait:
	case <-ctx.Done():
	}
	if h.srv != nil {
		_ = h.srv.Shutdown(ctx)
	}
}
