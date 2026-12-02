package chatagent_test

import (
	"context"
	"testing"
	"time"

	"github.com/joyboydata/kit/agui"
	"github.com/joyboydata/kit/hxecho/chatagent"
)

// The dummy must honor the Agui contract on its own: SendInput returns
// fast, the stream replays the snapshot then goes live, and every run
// ends terminal no matter which script was picked.
func TestDemoAguiRoundTrip(t *testing.T) {
	d := chatagent.NewDemoAgui()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	in := agui.RunInput{
		ThreadID: "t1",
		RunID:    "r1",
		Message:  agui.Message{ID: "m1", Role: "user", Text: "hey"},
	}
	if err := d.SendInput(ctx, in); err != nil {
		t.Fatal(err)
	}

	ch, err := d.Stream(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	var got []agui.Event
	for e := range ch {
		got = append(got, e)
	}
	if len(got) == 0 {
		t.Fatal("stream ended with no events")
	}
	last := got[len(got)-1].Type
	if last != agui.EventRunFinished && last != agui.EventRunError {
		t.Fatalf("stream closed at %q, want a run terminal", last)
	}

	tr := d.Transcript("t1")
	if len(tr) != len(got) {
		t.Fatalf("transcript has %d events, stream delivered %d", len(tr), len(got))
	}
	msgs := agui.Fold(tr)
	foundUser, foundAssistant := false, false
	for _, m := range msgs {
		if m.Role == "user" && m.Text == "hey" {
			foundUser = true
		}
		if m.Role == "assistant" && m.Text != "" {
			foundAssistant = true
		}
	}
	if !foundUser {
		t.Fatalf("transcript lost the user turn: %+v", msgs)
	}
	if last == agui.EventRunFinished && !foundAssistant {
		t.Fatalf("finished run has no assistant text: %+v", msgs)
	}
}
