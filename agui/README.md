# agui

`agui` is the shared language between agent runners, stores, and widgets
in server-rendered Go apps: plain types plus an in-process event log that
validates what goes in and derives what to show. No transport, no
framework, no agent runtime: just the protocol core every piece speaks.

The runner appends events to a `Log`, the handler folds the log to
`[]Message` and renders it, the stream replays the same log. ADK mapping
lives in `adkruntime`; persistence lives in the store.

Follows the [AG-UI 1.0 spec](https://docs.ag-ui.com/spec/1.0/index.md) for the event model and patterns:
[envelope + identifiers](https://docs.ag-ui.com/spec/1.0/basic/index.md),
[run input](https://docs.ag-ui.com/spec/1.0/basic/run-input.md),
[streaming / snapshot-delta / interrupt-resume](https://docs.ag-ui.com/spec/1.0/basic/patterns/index.md),
[8 event families](https://docs.ag-ui.com/spec/1.0/events/index.md).
It differs in one deliberate way: the spec transfers events across the
wire; this library does not implement wire transfer. Events stay
in-process, and only rendered UI leaves the server.

## Events and concepts

8 families, 31 types. Each links to its spec page:

| Family | Events | Spec |
|---|---|---|
| Runs and steps | `RUN_STARTED` `RUN_FINISHED` `RUN_ERROR` `STEP_STARTED` `STEP_FINISHED` | [lifecycle](https://docs.ag-ui.com/spec/1.0/events/lifecycle.md) |
| Text | `TEXT_MESSAGE_START` `CONTENT` `END` `CHUNK` | [text](https://docs.ag-ui.com/spec/1.0/events/text-messages.md) |
| Tools | `TOOL_CALL_START` `ARGS` `END` `CHUNK` `RESULT` | [tools](https://docs.ag-ui.com/spec/1.0/events/tool-calls.md) |
| Reasoning | `REASONING_START` `END` `MESSAGE_START` `CONTENT` `END` `CHUNK` `ENCRYPTED_VALUE` | [reasoning](https://docs.ag-ui.com/spec/1.0/events/reasoning.md) |
| State | `STATE_SNAPSHOT` `STATE_DELTA` `MESSAGES_SNAPSHOT` | [state](https://docs.ag-ui.com/spec/1.0/events/state.md) |
| Activity | `ACTIVITY_SNAPSHOT` `ACTIVITY_DELTA` | [activity](https://docs.ag-ui.com/spec/1.0/events/activity.md) |
| Subagents | `SUBAGENT_STARTED` `FINISHED` `ERROR` | [subagents](https://docs.ag-ui.com/spec/1.0/events/subagents.md) |
| Passthrough | `RAW` `CUSTOM` | [passthrough](https://docs.ag-ui.com/spec/1.0/events/passthrough.md) |

Concepts: [run input](https://docs.ag-ui.com/spec/1.0/basic/run-input.md) (one message opens a run),
[interrupts + resume](https://docs.ag-ui.com/spec/1.0/basic/patterns/interrupt-resume.md) (a run ends asking, the next answers),
[snapshot-delta](https://docs.ag-ui.com/spec/1.0/basic/patterns/snapshots.md) (replace wholesale, amend by patch),
[frontend tools](https://docs.ag-ui.com/spec/1.0/events/tool-calls.md) (the app executes, the agent proposes).

## Order, lifecycle, hierarchy

A stream carries one or more runs. It MUST begin with `RUN_STARTED` (or
`RUN_ERROR` when the run fails before opening), anything else first is a
protocol violation. A run closes with exactly one terminal:
`RUN_FINISHED` (success / interrupt / cancelled) or `RUN_ERROR`. The next
run opens with a fresh `RUN_STARTED`; terminals never reopen. Full rules:
[lifecycle](https://docs.ag-ui.com/spec/1.0/events/lifecycle.md).

```
RUN_STARTED → (steps | messages | tools | reasoning | state | activity | subagents)* → RUN_FINISHED | RUN_ERROR
```

Inside a run, streaming families open, extend, and close in order: one
`START` opens an item, `CONTENT`/`ARGS` deltas extend it, one `END` closes
it (`CHUNK` compresses the three). Content before `START`, after `END`,
or outside an open run is rejected; a second terminal for one run is
rejected; `Append` dedupes exact duplicates so retries are safe.

Hierarchy: a run owns steps and messages; a message owns its tool calls
(`TOOL_CALL_START.parentMessageId` + `toolCallId` tie args, end, and
result together); reasoning and activity hang off the message sequence;
subagent work carries `subagentRunId` per invocation, nested via
`parentSubagentRunId`, interleaved freely. A run MUST NOT finish with an
open message, call, step, or invocation. Close inner items before the
terminal. `RUN_ERROR` abandons everything still open. `TOOL_CALL_RESULT`
is standalone: it answers a call without reopening it. A result MAY arrive
in the same run (agent-executed tool) or never arrive in-stream at all — a
client-executed tool's result returns as a `role: "tool"` message in the
next run's input instead.

### Failed tool calls

A failed tool is still an answer, never a run failure: `TOOL_CALL_RESULT.error`
(draft 1.1, mirrored as `ToolMessage.error`) marks the call failed while `content`/
`result` still describes what happened — error rides alongside content, never
instead of it, so peers that drop `error` keep the explanation. Absent `error`
means no failure reported, never proof of success; any present value (empty
included on the wire) counts as failed. Producers MUST NOT send empty — say it
in words — and SHOULD make content describe the failure; a continuation MUST
answer every pending call, including declined ones. In this library: fold keeps
the flag on `ToolCall.Error` (plus `Message.Error` for `role: "tool"` history
messages), snapshots replace wholesale so they carry whatever error applies,
`Emitter.ToolResultError` refuses empty messages, and the ADK bridge maps the
genai `FunctionResponse` `"error"` detail onto the same flag.

```
thread
└── run  (RUN_STARTED … RUN_FINISHED | RUN_ERROR)
    ├── step  (STEP_STARTED … STEP_FINISHED)
    ├── message  (TEXT_MESSAGE_START … CONTENT* … END)
    │   └── tool call  (TOOL_CALL_START … ARGS* … END)
    │       └── result  (TOOL_CALL_RESULT, standalone; .error marks failure)
    ├── reasoning  (REASONING_START … MESSAGE* … END)
    ├── activity  (ACTIVITY_SNAPSHOT … DELTA*)
    ├── state  (STATE_SNAPSHOT | STATE_DELTA, MESSAGES_SNAPSHOT)
    └── subagent invocation  (SUBAGENT_STARTED … FINISHED | ERROR)
        └── own messages / tools / steps (same shapes, tagged subagentRunId)
```

## How to use

One `Log` per thread. The runner writes through an `Emitter`, the page
folds for first paint, the stream replays for live updates:

```go
// Write: runner side. Emitter is the only way in; callers mint all IDs.
l := agui.NewLog("thread-1")
em := agui.NewEmitter(l)
_ = em.StartRun(agui.RunInput{ThreadID: "thread-1", RunID: "run-1"})
_ = em.StartText("m-1", "assistant")
_ = em.WriteText("m-1", "Hello")
_ = em.EndText("m-1")
_ = em.FinishRun(&agui.Usage{Input: 3, Output: 5, Total: 8}, "model-x")

// Read: handler side. Fold derives what to render.
msgs := l.Fold() // [{ID:m-1 Role:assistant Text:Hello}]

// Replay: stream side. Same log, snapshot first, then live events.
for _, e := range l.List() { send(e) } // then subscribe for appends
```
