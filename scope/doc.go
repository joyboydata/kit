// Package scope is Kit's single identity mechanism: hierarchical,
// self-describing resource paths shared by every subsystem.
//
// A scope is a chain of typed segments ("user=u1/app=a1/") with the
// user always at the root of user-owned data. Stores build keys from
// it, runtimes validate mandatory segments from it, HTTP mounts derive
// it from the request once and thread it everywhere instead of
// re-deriving ownership per call site.
package scope
