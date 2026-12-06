// Package jev is a stdlib-only Go client for TypeSafe Jev, the first
// System One model. Send state plus typed questions, get structured answers
// your code can branch on — no text parsing.
//
// Start with New, then SystemOne:
//
//	client, err := jev.New(jev.WithModel(jev.ModelLatest))
//	resp, err := client.SystemOne(ctx, state, map[string]jev.Question{
//	    "is_urgent": jev.Noul("The message conveys urgency"),
//	})
//
// See README.md for the full guide: question types, state shape, images,
// models, errors, and retries.
package jev
