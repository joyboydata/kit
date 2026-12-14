package agui

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// Failed tool calls stay answers: error rides alongside content, the run is
// untouched, and absence never reads as success.
func TestToolResultErrorRoundTrip(t *testing.T) {
	l := NewLog("thread-1")
	em := NewEmitter(l)
	require.NoError(t, em.StartRun(RunInput{ThreadID: "thread-1", RunID: "run-1"}))
	require.NoError(t, em.StartTool("m-1", "t-1", "search"))
	require.NoError(t, em.EndTool("t-1"))
	require.NoError(t, em.ToolResultError("m-1", "t-1", "timeout after 10s", "service timed out"))
	require.NoError(t, em.FinishRun(nil, "model-x"))

	msgs := l.Fold()
	require.Len(t, msgs, 1)
	require.Len(t, msgs[0].ToolCalls, 1)
	tc := msgs[0].ToolCalls[0]
	require.Equal(t, "timeout after 10s", tc.Result)
	require.NotNil(t, tc.Error)
	require.Equal(t, "service timed out", *tc.Error)
	require.True(t, ToolFailed(tc.Error))

	// Snapshot preserves the flag: wholesale replace carries the error.
	require.NoError(t, em.StartRun(RunInput{ThreadID: "thread-1", RunID: "run-2"}))
	require.NoError(t, em.SnapshotMessages(msgs))
	require.NoError(t, em.FinishRun(nil, "model-x"))
	got := Fold(l.List())
	require.Len(t, got, 1)
	require.NotNil(t, got[0].ToolCalls[0].Error)
}

func TestToolResultErrorRejectsEmpty(t *testing.T) {
	l := NewLog("thread-1")
	em := NewEmitter(l)
	require.NoError(t, em.StartRun(RunInput{ThreadID: "thread-1", RunID: "run-1"}))
	require.Error(t, em.ToolResultError("m-1", "t-1", "x", ""),
		"producer MUST NOT send empty: say it in words")
	require.Error(t, em.ForSubagent("s-1").ToolResultError("m-1", "t-1", "x", ""))
}

func TestToolResultErrorWireShape(t *testing.T) {
	// Absent error decodes to nil (no failure reported); empty decodes to
	// non-nil (failed with no reason) and validates without killing the run.
	var absent Event
	require.NoError(t, json.Unmarshal([]byte(`{"type":"TOOL_CALL_RESULT","runId":"r","messageId":"m","toolCallId":"t"}`), &absent))
	require.Nil(t, absent.Error)
	require.False(t, ToolFailed(absent.Error))
	require.NoError(t, absent.Validate())

	var empty Event
	require.NoError(t, json.Unmarshal([]byte(`{"type":"TOOL_CALL_RESULT","runId":"r","messageId":"m","toolCallId":"t","error":""}`), &empty))
	require.NotNil(t, empty.Error, "empty must survive the wire, not collapse into absent")
	require.True(t, ToolFailed(empty.Error))
	require.NoError(t, empty.Validate())

	// Encode keeps the distinction: nil omits, empty emits.
	raw, err := Encode(Event{Type: EventToolCallResult, Error: StrPtr("")})
	require.NoError(t, err)
	require.Contains(t, string(raw), `"error":""`)
	raw, err = Encode(Event{Type: EventToolCallResult})
	require.NoError(t, err)
	require.NotContains(t, string(raw), "error")
}

func TestToolMessageErrorStripping(t *testing.T) {
	in := RunInput{Messages: []Message{
		{ID: "m-1", Role: "tool", Text: "boom", Error: StrPtr("denied")},
		{ID: "m-2", Role: "activity", Text: "x"},
	}}
	got := in.StrippedMessages()
	require.Len(t, got, 1, "activity never travels")
	require.NotNil(t, got[0].Error)
	require.Equal(t, "denied", *got[0].Error)
	require.NotSame(t, in.Messages[0].Error, got[0].Error, "no pointer aliasing")
}
