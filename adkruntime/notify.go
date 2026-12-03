package adkruntime

import (
	"context"
	"sync"

	"google.golang.org/adk/v2/session"
)

// notifyService decorates a session.Service with wakeups. Reads pass
// through; AppendEvent persists then wakes the thread's subscribers,
// plus run-lifecycle subscribers when the event carries a terminal
// outcome marker.
type notifyService struct {
	session.Service
	mu   sync.Mutex
	subs map[threadKey]map[chan struct{}]struct{}
	runs map[chan struct{}]struct{}
}

type threadKey struct {
	app, user, session string
}

func wrapSessions(svc session.Service) *notifyService {
	return &notifyService{
		Service: svc,
		subs:    map[threadKey]map[chan struct{}]struct{}{},
		runs:    map[chan struct{}]struct{}{},
	}
}

// AppendEvent persists the event, then wakes subscribers. A failed
// persist wakes nobody.
func (n *notifyService) AppendEvent(ctx context.Context, sess session.Session, ev *session.Event) error {
	if n == nil || n.Service == nil {
		return nil
	}
	if err := n.Service.AppendEvent(ctx, sess, ev); err != nil {
		return err
	}
	n.broadcast(keyOf(sess))
	if _, ok := parseMarker(ev); ok {
		n.broadcastRuns()
	}
	return nil
}

func keyOf(sess session.Session) threadKey {
	return threadKey{app: sess.AppName(), user: sess.UserID(), session: sess.ID()}
}

func (n *notifyService) subscribe(app, user, sessionID string) (wake chan struct{}, cancel func()) {
	if n == nil {
		ch := make(chan struct{})
		close(ch)
		return ch, func() {}
	}
	key := threadKey{app: app, user: user, session: sessionID}
	ch := make(chan struct{}, 1)
	n.mu.Lock()
	set, ok := n.subs[key]
	if !ok {
		set = map[chan struct{}]struct{}{}
		n.subs[key] = set
	}
	set[ch] = struct{}{}
	n.mu.Unlock()
	return ch, func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		if set, ok := n.subs[key]; ok {
			delete(set, ch)
			if len(set) == 0 {
				delete(n.subs, key)
			}
		}
	}
}

func (n *notifyService) broadcast(key threadKey) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for ch := range n.subs[key] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (n *notifyService) subscribeRuns() (wake chan struct{}, cancel func()) {
	if n == nil {
		ch := make(chan struct{})
		close(ch)
		return ch, func() {}
	}
	ch := make(chan struct{}, 1)
	n.mu.Lock()
	n.runs[ch] = struct{}{}
	n.mu.Unlock()
	return ch, func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		delete(n.runs, ch)
	}
}

func (n *notifyService) broadcastRuns() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for ch := range n.runs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
