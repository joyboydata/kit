// Package hxecho is a collection of pluggable Echo applications.
//
// Every app in the collection shares one seam: it registers itself on
// an *echo.Echo. The host composes apps without knowing their internals:
//
//	e := echo.New()
//	var apps []hxecho.Application = []hxecho.Application{dashboard, chat}
//	for _, a := range apps {
//		if err := a.Register(e); err != nil {
//			log.Fatal(err) // duplicate route: fix the declaration, not the router
//		}
//	}
//
// rest is the resource-centric handler abstraction: one URL, N
// ?view representations, mutations, and SSE streams — HTMX policy
// applied as framework code, not repeated per handler.
//
// chatagent is the chat widget: agui is the connection from the agent
// server app to the client (event log plus run execution), and
// chatagent is the Echo application that mounts that connection as UI.
// It composes rest internally; hosts never see the difference between
// the two apps.
//
// Shared rules: sub-paths are always relative, unmatched paths stay
// app-owned (no framework catch-all), bytes skip layouts, Register
// refuses duplicate routes instead of shadowing them, and every app
// dumps its route table for tests to audit.
package hxecho

import "github.com/labstack/echo/v5"

// Application is the one seam every hxecho app implements. Register
// returns an error instead of registering anything when two routes
// claim the same method+path, so a clash fails loudly instead of
// silently shadowing a handler.
type Application interface {
	Register(e *echo.Echo) error
}
