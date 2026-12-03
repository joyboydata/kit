package adkruntime

import (
	"github.com/joyboydata/kit/agui"
	"google.golang.org/adk/v2/session"
)

// turnSeg is one run sliced by marker position in feed order.
type turnSeg struct {
	runID   string
	start   int
	end     int // terminal marker index, -1 when open
	outcome string
}

// collectTurns scans feed order: first Start positions turn order.
func collectTurns(evs []*session.Event) []turnSeg {
	startIdx := map[string]int{}
	var order []string
	termIdx := map[string]int{}
	termOutcome := map[string]string{}
	for i, ev := range evs {
		if ev == nil {
			continue
		}
		for k := range ev.Actions.StateDelta {
			runID, field, ok := splitMarkerKey(k)
			if !ok {
				continue
			}
			switch field {
			case "started":
				if _, seen := startIdx[runID]; !seen {
					startIdx[runID] = i
					order = append(order, runID)
				}
			case "outcome":
				if _, seen := termIdx[runID]; !seen {
					termIdx[runID] = i
					if m, ok := parseMarker(ev); ok {
						termOutcome[runID] = m.outcome
					} else {
						termOutcome[runID] = outcomeSuccess
					}
				}
			}
		}
	}
	var out []turnSeg
	for _, id := range order {
		end, ok := termIdx[id]
		if !ok {
			end = -1
		}
		out = append(out, turnSeg{runID: id, start: startIdx[id], end: end, outcome: termOutcome[id]})
	}
	return out
}

// buildEvents projects the session log onto an agui.Event log: per turn,
// RUN_STARTED, content triads, then RUN_FINISHED / RUN_ERROR. Open runs
// stay open. Stateless: derived on every read, nothing extra stored.
func buildEvents(threadID string, evs []*session.Event) []agui.Event {
	l := agui.NewLog(threadID)
	for _, t := range collectTurns(evs) {
		var slice []*session.Event
		if t.end >= 0 {
			slice = evs[t.start : t.end+1]
		} else {
			slice = evs[t.start:]
		}
		msgs := agui.FoldADK(slice)
		for i := range msgs {
			msgs[i].RunID = t.runID // turn owns the run, not the invocation
		}
		em := agui.NewEmitter(l)
		if err := em.StartRun(agui.RunInput{ThreadID: threadID, RunID: t.runID}); err != nil {
			continue
		}
		for _, e := range agui.ADKEvents(threadID, t.runID, msgs) {
			_, _ = l.Append(e)
		}
		if t.end < 0 {
			continue
		}
		if t.outcome == outcomeError {
			msg, code, _ := agui.ADKRunError(slice)
			if msg == "" {
				msg = "agent run failed"
			}
			_ = em.FailRunEx(msg, code, nil, nil)
		} else {
			end, ok := agui.ADKRunEnd(slice)
			if !ok {
				end = agui.RunEnd{}
			}
			_ = em.FinishRunEx(end)
		}
	}
	return l.List()
}
