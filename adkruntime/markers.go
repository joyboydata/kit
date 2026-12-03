package adkruntime

import (
	"context"
	"strings"

	"github.com/joyboydata/kit/agui"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

// Marker schema: turn.<runID>.<field>. Content-less StateDelta events.
// outcome is success|error; started marks dispatch.
const (
	markerPrefix    = "turn."
	outcomeSuccess  = "success"
	outcomeError    = "error"
)

// appendStart records dispatch: the run is open until a terminal marker
// with the same runID lands.
func appendStart(ctx context.Context, svc session.Service, sess session.Session, runID string) error {
	ev := session.NewEvent(ctx, "")
	ev.Actions.StateDelta = map[string]any{markerPrefix + runID + ".started": "1"}
	return svc.AppendEvent(ctx, sess, ev)
}

// appendTerminal records the turn close. Model/message ride the marker
// for Fold enrichment; Content stays nil so the transcript skips it.
func appendTerminal(ctx context.Context, svc session.Service, sess session.Session, runID, outcome, message, model string) error {
	delta := map[string]any{markerPrefix + runID + ".outcome": outcome}
	if message != "" {
		delta[markerPrefix+runID+".message"] = message
	}
	if model != "" {
		delta[markerPrefix+runID+".model"] = model
	}
	ev := session.NewEvent(ctx, "")
	ev.Actions.StateDelta = delta
	return svc.AppendEvent(ctx, sess, ev)
}

type termMarker struct {
	runID   string
	outcome string
	model   string
	message string
}

// parseMarker reads one terminal marker. ok=false for Start markers,
// non-marker deltas, and mixed-turn keys.
func parseMarker(ev *session.Event) (termMarker, bool) {
	var m termMarker
	found := false
	if ev == nil {
		return m, false
	}
	for k, v := range ev.Actions.StateDelta {
		runID, field, ok := splitMarkerKey(k)
		if !ok {
			continue
		}
		if m.runID == "" {
			m.runID = runID
		} else if m.runID != runID {
			continue
		}
		s, _ := v.(string)
		switch field {
		case "outcome":
			if s != outcomeSuccess && s != outcomeError {
				return termMarker{}, false
			}
			m.outcome = s
			found = true
		case "model":
			m.model = s
		case "message":
			m.message = s
		}
	}
	if !found {
		return termMarker{}, false
	}
	return m, true
}

func splitMarkerKey(k string) (runID, field string, ok bool) {
	rest, found := strings.CutPrefix(k, markerPrefix)
	if !found {
		return "", "", false
	}
	idx := strings.LastIndex(rest, ".")
	if idx < 0 {
		return "", "", false
	}
	return rest[:idx], rest[idx+1:], true
}

type openRun struct {
	runID  string
	prompt string
}

// openRuns returns dispatched runs with no terminal marker, in feed
// order. Prompt is the latest user text at or before dispatch; empty
// when the turn was resumed without fresh input.
func openRuns(evs []*session.Event) []openRun {
	terminal := map[string]bool{}
	started := map[string]bool{}
	promptAt := map[string]string{}
	lastUser := ""
	var order []string
	for _, ev := range evs {
		if ev == nil {
			continue
		}
		if ev.Content != nil && ev.Content.Role == "user" {
			if t := userText(ev); t != "" {
				lastUser = t
			}
		}
		for k := range ev.Actions.StateDelta {
			runID, field, ok := splitMarkerKey(k)
			if !ok {
				continue
			}
			switch field {
			case "started":
				if !started[runID] {
					started[runID] = true
					order = append(order, runID)
					promptAt[runID] = lastUser
				}
			case "outcome":
				terminal[runID] = true
			}
		}
	}
	var out []openRun
	for _, id := range order {
		if !terminal[id] {
			out = append(out, openRun{runID: id, prompt: promptAt[id]})
		}
	}
	return out
}

func userText(ev *session.Event) string {
	if ev == nil || ev.Content == nil {
		return ""
	}
	var sb strings.Builder
	for _, p := range ev.Content.Parts {
		if p == nil || p.Text == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(p.Text)
	}
	return sb.String()
}

// drainEvents collects a session's events in feed order. Nil-safe.
func drainEvents(sess session.Session) []*session.Event {
	if sess == nil {
		return nil
	}
	var out []*session.Event
	for ev := range sess.Events().All() {
		out = append(out, ev)
	}
	return out
}

// latestUserText returns the last user-role text in feed order.
func latestUserText(evs []*session.Event) string {
	out := ""
	for _, ev := range evs {
		if ev == nil || ev.Content == nil || ev.Content.Role != "user" {
			continue
		}
		if t := userText(ev); t != "" {
			out = t
		}
	}
	return out
}

// userContent builds the ADK user message from AGUI input: explicit
// Message.Text plus user-role history, plus resume answers as
// FunctionResponses keyed by interrupt ID.
func userContent(in agui.RunInput) *genai.Content {
	var parts []*genai.Part
	if in.Message.Text != "" {
		parts = append(parts, &genai.Part{Text: in.Message.Text})
	}
	for _, m := range in.Messages {
		if m.Role != "user" || m.Text == "" {
			continue
		}
		parts = append(parts, &genai.Part{Text: m.Text})
	}
	for _, r := range in.Resume {
		if r.InterruptID == "" {
			continue
		}
		resp := map[string]any{}
		if r.Payload != nil {
			resp["payload"] = r.Payload
		}
		if r.Status != "" {
			resp["status"] = r.Status
		}
		parts = append(parts, &genai.Part{
			FunctionResponse: &genai.FunctionResponse{ID: r.InterruptID, Response: resp},
		})
	}
	if len(parts) == 0 {
		parts = append(parts, &genai.Part{Text: ""})
	}
	return &genai.Content{Role: "user", Parts: parts}
}
