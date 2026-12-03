// Package agui is the shared language between agent runners, stores, and
// widgets in server-rendered Go apps: plain types plus an in-process event
// log that validates what goes in and derives what to show.
//
// No transport, no framework, no agent runtime — just the protocol core
// every piece speaks. The runner appends events to a Log, the handler folds
// the log to []Message and renders it, the stream replays the same log.
// ADK mapping lives in adkruntime; persistence lives in the store.
//
// The contract is stable: envelope (one JSON object per event, camelCase,
// absent-means-absent), server-assigned seq, caller-minted IDs,
// START → CONTENT → END triads with Append-enforced order, and a total
// outcome-agnostic Fold. See README.md for the provides/not split and the
// worked example.
package agui
