package rest

// Routes() audit table: the dump that catches the next silent misroute.
// It must mirror Register exactly (same join, same method defaulting).

import (
	"net/http"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"
)

func TestRoutesMirrorsRegister(t *testing.T) {
	app := App{
		Resources: []Resource{
			{
				Path: "/apps",
				Representations: []Representation{{Name: "", Handler: func(c *echo.Context) (templ.Component, error) {
					return text("apps"), nil
				}}},
				Mutations: []Mutation{
					{Path: "save", Handler: func(c *echo.Context) (templ.Component, error) {
						return text("x"), nil
					}},
					{Method: http.MethodPatch, Path: "/:id", Handler: func(c *echo.Context) (templ.Component, error) {
						return text("x"), nil
					}},
					{Method: http.MethodDelete, Path: "files/:name", Handler: func(c *echo.Context) (templ.Component, error) {
						return text("x"), nil
					}},
				},
				Streams: []Stream{
					{Path: "events", Events: []Event{{
						Name:   "apps",
						Render: func(c *echo.Context) (templ.Component, error) { return text("x"), nil },
					}}},
				},
			},
			{
				Path:            "/status/stream",
				Representations: []Representation{},
				Streams: []Stream{
					{Path: "", Events: []Event{{
						Name:   "status",
						Render: func(c *echo.Context) (templ.Component, error) { return text("x"), nil },
					}}},
				},
			},
		},
	}

	want := []string{
		"GET /apps",                // resource
		"POST /apps/save",          // relative mutation
		"PATCH /apps/:id",          // leading-/ mutation joins
		"DELETE /apps/files/:name", // nested mutation
		"GET /apps/events",         // relative stream
		"GET /status/stream",       // resource + empty stream path
	}

	routes := app.Routes()
	got := map[string]bool{}
	for _, r := range routes {
		got[r.Method+" "+r.Path] = true
	}
	for _, k := range want {
		if !got[k] {
			t.Fatalf("Routes() missing %q; got %v", k, routes)
		}
	}
	if len(routes) != 6 {
		t.Fatalf("Routes() = %v, want exactly 6 entries (no root escapes)", routes)
	}

	// And Echo must serve exactly that table — no more, no less.
	e := echo.New()
	if err := app.Register(e); err != nil {
		t.Fatal(err)
	}
	echoRoutes := map[string]bool{}
	for _, r := range e.Router().Routes() {
		echoRoutes[r.Method+" "+r.Path] = true
	}
	for k := range got {
		if !echoRoutes[k] {
			t.Fatalf("echo missing route %q; echo has %v", k, e.Router().Routes())
		}
	}
}

func TestRegisterRefusesDuplicateRoutes(t *testing.T) {
	mk := func(path string) App {
		return App{Resources: []Resource{{
			Path:            path,
			Representations: []Representation{{Name: "", Handler: func(c *echo.Context) (templ.Component, error) { return text("x"), nil }}},
		}}}
	}

	// Twice in one App.
	e := echo.New()
	if err := (App{Resources: append(mk("/a").Resources, mk("/a").Resources...)}).Register(e); err == nil {
		t.Fatalf("Register with duplicate resource paths = nil error, want clash")
	} else if !strings.Contains(err.Error(), "GET /a") {
		t.Fatalf("clash error = %q, want it to name GET /a", err)
	}
	if len(e.Router().Routes()) != 0 {
		t.Fatalf("failed Register left %d routes, want none (all or nothing)", len(e.Router().Routes()))
	}

	// Against a route already on the Echo instance.
	e2 := echo.New()
	if err := mk("/a").Register(e2); err != nil {
		t.Fatal(err)
	}
	if err := mk("/a").Register(e2); err == nil {
		t.Fatalf("second Register = nil error, want clash with the existing route")
	}

	// Distinct paths still compose.
	e3 := echo.New()
	if err := (App{Resources: append(mk("/a").Resources, mk("/b").Resources...)}).Register(e3); err != nil {
		t.Fatalf("distinct paths Register = %v, want nil", err)
	}
}
