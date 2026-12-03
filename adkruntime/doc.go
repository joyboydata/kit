// Package adkruntime is the durable, in-process multi-agent ADK host.
//
// One Runner per agent over one shared session.Service is the sole
// writer. Every control fact (dispatched, terminal outcome) lives as
// turn.* StateDelta markers in the session log, so restart is re-Get +
// re-fold + redispatch. It adopts the AGUI spec (event model + patterns)
// without a wire: AGUI events travel in-process through Go channels to
// the server renderer, and only rendered UI crosses the network. This
// package never touches the network; the host app owns the wire and
// calls Runtime directly.
package adkruntime
