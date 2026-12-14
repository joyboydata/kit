package adkruntime

import (
	"context"
	"testing"
	"time"

	"github.com/joyboydata/kit/agui"
	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func TestFoldADKToolError(t *testing.T) {
	ctx := context.Background()
	call := session.NewEvent(ctx, "inv-1")
	call.Author = "writer"
	call.Content = &genai.Content{Role: "model", Parts: []*genai.Part{
		{FunctionCall: &genai.FunctionCall{ID: "c1", Name: "book", Args: map[string]any{"seat": "1A"}}},
	}}
	call.Timestamp = time.UnixMilli(2000)
	resp := session.NewEvent(ctx, "inv-1")
	resp.Author = "writer"
	resp.Content = &genai.Content{Role: "model", Parts: []*genai.Part{
		{FunctionResponse: &genai.FunctionResponse{ID: "c1", Response: map[string]any{
			"output": "partial hold",
			"error":  "cabin full",
		}}},
	}}
	resp.Timestamp = time.UnixMilli(2001)

	msgs := FoldADK([]*session.Event{call, resp})
	require.Len(t, msgs, 1)
	require.Len(t, msgs[0].Blocks, 1)
	got := msgs[0].Blocks[0].Call
	require.NotNil(t, got)
	require.True(t, got.IsError)
	require.Equal(t, "cabin full", got.Error)
	require.Contains(t, got.Result, "cabin full", "content survives alongside the flag")

	events := ADKEvents("th-1", "run-1", msgs)
	var res *agui.Event
	for i := range events {
		if events[i].Type == agui.EventToolCallResult {
			res = &events[i]
		}
		require.NoError(t, events[i].Validate())
	}
	require.NotNil(t, res, "error still answers the call")
	require.NotNil(t, res.Error)
	require.Equal(t, "cabin full", *res.Error)

	// Folded back through the log, the failure flag survives.
	l := agui.NewLog("th-1")
	em := agui.NewEmitter(l)
	require.NoError(t, em.StartRun(agui.RunInput{ThreadID: "th-1", RunID: "inv-1"}))
	for _, e := range events {
		_, err := l.Append(e)
		require.NoError(t, err)
	}
	folded := l.Fold()
	require.Len(t, folded[0].ToolCalls, 1)
	require.NotNil(t, folded[0].ToolCalls[0].Error)
}

func TestFoldADKToolErrorShapes(t *testing.T) {
	// Structured error detail encodes as JSON; empty detail never marks failure.
	ctx := context.Background()
	mkResp := func(id string, response map[string]any) []*session.Event {
		call := session.NewEvent(ctx, "inv-1")
		call.Author = "w"
		call.Content = &genai.Content{Role: "model", Parts: []*genai.Part{
			{FunctionCall: &genai.FunctionCall{ID: id, Name: "n"}},
		}}
		resp := session.NewEvent(ctx, "inv-1")
		resp.Author = "w"
		resp.Content = &genai.Content{Role: "model", Parts: []*genai.Part{
			{FunctionResponse: &genai.FunctionResponse{ID: id, Response: response}},
		}}
		return []*session.Event{call, resp}
	}

	msgs := FoldADK(mkResp("s1", map[string]any{"error": map[string]any{"code": "LOCKED"}}))
	require.True(t, msgs[0].Blocks[0].Call.IsError)
	require.Contains(t, msgs[0].Blocks[0].Call.Error, "LOCKED")

	msgs = FoldADK(mkResp("s2", map[string]any{"output": "ok"}))
	require.False(t, msgs[0].Blocks[0].Call.IsError)
	require.Empty(t, msgs[0].Blocks[0].Call.Error)

	msgs = FoldADK(mkResp("s3", map[string]any{"error": ""}))
	require.False(t, msgs[0].Blocks[0].Call.IsError, "empty detail is absent, not failed")
}
