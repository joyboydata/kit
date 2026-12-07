// Package scalev is a stdlib-only Go client for the Scalev v3 API.
//
// Start with New, then call a domain service:
//
//	client, err := scalev.New(scalev.WithAPIKey(key))
//	stores, err := client.Stores.Simplified(ctx)
//
// OAuth installations use WithOAuthToken plus WithBusinessUID when the token
// spans more than one business. See README.md for the auth families,
// service map, and migration notes.
//
// Source of truth: https://github.com/scalevcom/api-openapi and
// https://dev.scalev.com/reference/llms.txt.
package scalev
