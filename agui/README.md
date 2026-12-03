# agui

Frozen, stdlib-only chat protocol core: one JSON object per event,
an append-only per-thread log, and a fold that derives what to show.
No transport, no framework — the shared language between agent
runners, stores, and widgets.

## Shape

| Layer | Files | What |
|---|---|---|
| Protocol | `doc.go`, `event.go`, `input.go` | envelope, event types, run input, value types |
| Log | `log.go`, `emitter.go`, `stream.go`, `fold.go`, `patch.go` | append with validation, write cursor, stream lifecycle, message fold, state patches |
| Bridge | `runtime.go` | contract-only runtime surface (the ADK mapping lives in `adkruntime`) |

## Envelope

One JSON object per event, camelCase keys, absent-means-absent
(every field except `type` carries `omitempty`). `Encode`/`Decode`
are total: unknown event types decode fine, so old binaries keep
reading new streams.

Every event carries `threadId` (the stable conversation), `runId`
(one ephemeral execution; hop-runs chain via `parentRunId`), and a
server-assigned `seq` (1-based, contiguous per log). Deltas ride
`delta`; tool results ride `result`; terminal usage rides `usage` on
`RUN_FINISHED`; failures ride `message`/`code` on `RUN_ERROR`.

Identifiers name things, never mint them: `threadId` the
conversation, `runId` one execution, `messageId` one message slot,
`toolCallId` one tool invocation, `stepName` one step. The `Emitter`
mints nothing — callers supply all IDs, so retries reuse them and
`Append` dedupes exact duplicates.

## Triad discipline

Every streaming family is `START → (CONTENT|CHUNK)* → END`. Content
before `START`, after `END`, or outside an open run is rejected;
`FINISH`/`ERROR` close exactly the run they name, and a second
terminal for the same run is rejected.

```go
l := agui.NewLog("thread-1")
em := agui.NewEmitter(l)
_ = em.StartRun(agui.RunInput{ThreadID: "thread-1", RunID: "run-1"})
_ = em.StartText("m-1", "assistant")
_ = em.WriteText("m-1", "Hello")
_ = em.EndText("m-1")
_ = em.FinishRun(&agui.Usage{Input: 3, Output: 5, Total: 8}, "model-x")
msgs := l.Fold() // [{ID:m-1 Role:assistant Text:Hello}]
```

`Append` holds this frozen core; `AppendStream` adds the spec-1.0
stream lifecycle (fail-before-begin, late `RUN_ERROR`) without
touching it.

## The write cursor

`Emitter` (and `SubEmitter`, scoped to one subagent invocation) is the
only way events enter a log: runs (start/finish/fail/interrupt/
cancel), text turns, tool calls (start/args/end/result), reasoning
blocks, activity snapshots, state snapshot/patch, subagent frames —
plus `EmitRaw`/`EmitCustom` escape hatches. A returned error becomes
a terminal `FailRun` when the runner leaves the run open, so every run
ends terminal.

## Fold

`Fold` derives the user-visible messages from the event log: text
deltas concatenate into `Message.Text`; tool calls attach to the
parent `messageId`; reasoning folds into `Role: "reasoning"` messages;
activity snapshots fold into `Role: "activity"` messages amended by
deltas; `MESSAGES_SNAPSHOT` reconciles the list by ID. `RUN`/`STEP`/
`STATE`/`SUBAGENT`/`RAW`/`CUSTOM` frames and unknown types are
ignored — the fold is outcome-agnostic and total. State lives beside
the fold: `STATE_SNAPSHOT` replaces it wholesale, `STATE_DELTA`
amends it via RFC 6902 patches (`Log.StateOf` reads it back).

## Bridge

`runtime.go` is the contract-only `Runtime`/`Thread` surface (structs
with unexported fields, stub methods) — agent stacks implement the
real one (see `adkruntime`; the ADK→AGUI fold moved there).

`Append` validates everything it stores; anything it accepts is
already legal. That invariant is what lets widgets, stores, and
runners each hold a different piece without ever disagreeing.
