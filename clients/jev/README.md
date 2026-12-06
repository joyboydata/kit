# Jev

Stdlib-only Go client for [TypeSafe Jev](https://docs.typesafe.ai/introduction.md),
the first System One model. Send `state` + typed questions, get structured
answers your code can branch on. No text parsing.

Source of truth: [llms.txt](https://docs.typesafe.ai/llms.txt),
[System One API](https://docs.typesafe.ai/api/system-one.md),
[OpenAPI](https://api.typesafe.ai/openapi.json).

## What Jev is

One request evaluates one `state` against many independent questions in
parallel. Each question is a snap judgment — the kind a knowledgeable person
makes in seconds given the right context. Broad judgments decompose into
atomic questions; your code combines the answers with weights it owns.

| Question | Goal | Answer |
|---|---|---|
| `Choice` | pick one of N named options | `choice` + `probabilities` + `confidence` |
| `Score` | rate on your ordered rubric | `score` + `legend` + `probabilities` + `confidence` |
| `Noul` | is this true? (yes/no) | `noul` (0–1, no separate confidence) |
| `Box` | where is it in this image? | `box{top,bottom,left,right}` + `confidence` (nullable) |

Mix types freely in one request. Answers come back under the IDs you chose.
`model` selects the Jev build (`jev-latest` default); the response echoes the
versioned ID that answered, plus token `usage`.

## Quick start

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/joyboydata/kit/clients/jev"
)

func main() {
    // Reads TYPESAFE_API_KEY, TYPESAFE_BASE_URL, TYPESAFE_DEFAULT_MODEL.
    client, err := jev.New(jev.WithModel(jev.ModelLatest))
    if err != nil {
        log.Fatal(err)
    }

    ticket := "Our API returns 500 on every request, we can't process orders."

    resp, err := client.SystemOne(context.Background(), ticket, map[string]jev.Question{
        "department": jev.Choice(
            "Which team should handle this",
            map[string]jev.Content{
                "billing":   jev.Text("Payment or subscription issues"),
                "technical": jev.Text("Bugs or integration problems"),
                "sales":     jev.Text("Pricing or account questions"),
            },
        ),
        "frustration": jev.Score(
            "How frustrated the customer appears",
            []jev.Content{
                jev.Text("Calm, just stating facts"),
                jev.Text("Frustrated but civil"),
                jev.Text("Very angry, strong language"),
            },
        ),
        "is_urgent": jev.Noul("The message conveys urgency or time-sensitivity"),
    })
    if err != nil {
        log.Fatal(err)
    }

    fmt.Println(resp.Choices["department"].Choice)    // e.g. technical
    fmt.Println(resp.Scores["frustration"].Score)     // e.g. 0.59
    fmt.Println(resp.Nouls["is_urgent"].Noul)         // e.g. 0.99
    fmt.Println(resp.Model, resp.Usage.InputTokens)   // e.g. jev-1.14.0 428
}
```

## State

`state` is `any`: a string, object, or array. Prefer objects with named fields
so each question can cite a path in backticks (`` `ticket.messages[0].text` ``):

```go
state := map[string]any{
    "ticket_message": "My flight was cancelled. Can I get a refund?",
    "refund_policy":  "Cancelled flights are eligible for a full refund.",
}
resp, err := client.SystemOne(ctx, state, map[string]jev.Question{
    "refund_requested": jev.Noul("Does `ticket_message` request a refund?"),
})
```

Images go anywhere text goes — in `state`, `instructions`, or `criteria`.
Build one with `jev.ImageFromBytes(reference, format, data)` (`format` is
lowercased; only `png`/`jpg`/`jpeg`), write `photo.Ref()` wherever the image
belongs — as a whole value or inline in a longer string — and pass the image
to `jev.WithAssets`. Rules, enforced client-side before any HTTP call:

- Reference: non-blank, at most 1024 bytes, unique per request (a UUID per
  image per request is the API's recommendation). References match plain text
  anywhere in the request's strings; question IDs and Choice option names are
  never replaced.
- Data: raw bytes, non-empty. v1 sends base64 JSON (~33% overhead toward the
  32MiB body limit); multipart upload is deferred (see Not in v1).

Requests with assets — or with any `Box` question, even without assets — send
the `TypeSafe-Danger-Zone-Images: true` header automatically. Box questions
require Jev 1.14+.

```go
photo := jev.ImageFromBytes("door", "jpg", jpegBytes)
resp, err := client.SystemOne(ctx,
    map[string]any{"door": photo.Ref()},
    map[string]jev.Question{
        "person_present": jev.Noul("Is there a person in `door`?"),
    },
    jev.WithAssets(photo),
)
```

A `Box` answer is the target's edges as fractions of image height (`top`,
`bottom`, measured from the top) and width (`left`, `right`, from the left),
each 0–1. A Box always returns a location, so pair it with a Noul asking
whether the target is there at all:

```go
resp, err := client.SystemOne(ctx,
    map[string]any{"cam": photo.Ref()},
    map[string]jev.Question{
        "gesture_here": jev.Noul("Is a hand making a thumbs-up in `cam`?"),
        "gesture_at":   jev.Box("Locate the hand making a thumbs-up in `cam`."),
    },
    jev.WithAssets(photo),
)
if n := resp.Nouls["gesture_here"]; n != nil && n.Noul > 0.5 {
    box := resp.Boxes["gesture_at"].Box // e.g. {Top:0.2 Bottom:0.66 Left:0.19 Right:0.68}
    _ = box
}
```

## Questions

Question IDs are the map keys you file questions under; the model never sees
them, so write the full question in `instructions` even when the ID looks
self-explanatory. Constructors keep the call site readable; every field stays
settable:

```go
jev.Noul("Does `ticket_message` request a refund?")
jev.NoulWithCriteria("Is this spam?", &jev.NoulCriteria{
    True:  jev.Text("Unsolicited advertising"),
    False: jev.Text("A legitimate conversation"),
})
jev.Choice("Which team?", map[string]jev.Content{"a": jev.Text("...")}) // 1–255 options
jev.Score("How urgent?", []jev.Content{jev.Text("Can wait"), ...})       // 1–10 levels
jev.Box("Locate the red rectangle.")
```

`Content` is `any`; `Text`/`JSON` are identity helpers that keep call sites
reading the same for strings vs. structured values. `instructions` and each
`criteria` entry accept objects and arrays too, per
[Advanced: structure](https://docs.typesafe.ai/primitives/advanced.md):

```go
jev.Noul(jev.JSON(map[string]any{
    "task":   "Identify unsolicited advertising",
    "policy": []any{"Bulk offers count.", "Personal replies do not."},
}))
```

Patterns from the docs this client encourages:

- **Speculative fan-out** — ask everything the code might need in one request;
  ignore answers that turn out irrelevant. Extra questions cost tokens, not latency.
- **Companion Noul** — Choice always picks one, even when nothing fits. Pair it
  with `Noul("Does the message name any of ...?")` and read the Choice only on yes.
- **Composite scoring** — split one fuzzy judgment into several Scores, weight in code.
- **Confidence routing** — `confidence` (Choice/Score) and `noul` distance from 0.5
  decide act-now vs. escalate-to-human. See [Confidence](https://docs.typesafe.ai/confidence.md).

## Answers

`resp.Answers` maps your question IDs to a typed `Answer` union. The grouped
views (`Choices`, `Scores`, `Nouls`, `Boxes`) skip the type switch but hold
nil for missing IDs or answers of a different type — always guard:

```go
resp.Answers["department"].(*jev.ChoiceAnswer).Choice
if c := resp.Choices["department"]; c != nil {
    fmt.Println(c.Choice, c.Probabilities, c.Confidence)
}
```

Score `score` is the probability-weighted mean of levels — it can fall between
integers. `legend` repeats your criteria keyed by `"0"`, `"1"`, …, and
Score `Probabilities` uses the same keys; Choice `Probabilities` is keyed by
option name. `resp.Usage` counts billable input tokens; output tokens are
currently free. `SystemOneResponse` round-trips through JSON in the API's wire
shape, so golden files marshal/unmarshal directly.

## Models

```go
models, err := client.Models.List(ctx)
for _, m := range models.Models {
    fmt.Println(m.Name, m.ReleaseDate, m.Description)
}
// Pin a version once thresholds are tuned: jev.WithModel("jev-1.14.0")
```

Aliases: `jev-latest` → newest stable (SDK default), `jev-preview` → newest
build incl. previews. The response `model` field reports the versioned ID.

## Configuration

| Env | Option | Default |
|---|---|---|
| `TYPESAFE_API_KEY` (required) | `WithAPIKey` | — |
| `TYPESAFE_BASE_URL` | `WithBaseURL` | `https://api.typesafe.ai` |
| `TYPESAFE_DEFAULT_MODEL` | `WithModel` | `jev-latest` |

- `WithAPIKey` overrides the env var; an explicitly empty key fails instead of
  falling back. Keys are whitespace-trimmed; empty, whitespace/control-bearing,
  or non-ASCII keys are rejected in `New`, before any request.
- `WithBaseURL` points at another root implementing the TypeSafe OpenAPI spec
  (e.g. an AI gateway with its own key and model ID).
- `WithHTTPClient` swaps the transport (`http.DefaultClient` otherwise); the
  client never mutates it.
- `WithHeaders` sets defaults sent on every request — e.g.
  `TypeSafe-Danger-Zone-Long-Context: true` raises per-request and
  per-question context to 262k tokens.
- `WithRetry` sets the default retry policy (nil keeps the default).

`ctx` carries deadline/cancel on every call; `RetryPolicy.Timeout` is the
per-attempt timeout applied on top via a child context. To bound a whole
`SystemOne` call including retries, use `context.WithTimeout` yourself.

## Per-call overrides

```go
resp, err := client.SystemOne(ctx, state, questions,
    jev.WithAssets(photo),                           // images for this call
    jev.WithCallModel("jev-1.14.0"),                 // pin a version for this call
    jev.WithCallHeaders(map[string]string{"X-Trace": traceID}),
    jev.WithRetryPolicy(&jev.RetryPolicy{}),         // MaxRetries 0: no retries
)
```

Available `CallOption`s: `WithAssets`, `WithCallModel`, `WithCallHeaders`,
`WithRetryPolicy` (nil keeps the client default).

## Errors

```go
resp, err := client.SystemOne(ctx, state, questions)
if err != nil {
    var apiErr *jev.APIError
    if errors.As(err, &apiErr) {
        fmt.Println(apiErr.Status, apiErr.RequestID, apiErr.Detail())
        if d, ok := apiErr.RetryAfter(); ok { /* server asked to wait d */ }
    }
    var connErr *jev.ConnectionError // failed without an HTTP response
    var timeoutErr *jev.TimeoutError // exceeded RetryPolicy.Timeout; Timeout() bool
    _, _ = connErr, timeoutErr
}
```

- `*jev.APIError`: `Status`, `Body`, `Headers`, `Endpoint`, `RequestID`
  (the `x-typesafe-request-id` header; the name lives in `RequestIDHeader`).
  `Detail()` extracts the server's explanation (string detail, 422 field list
  as `path: message`, else raw body). Predicates: `IsBadRequest` (400, incl.
  >32MiB body, >64 nesting, non-finite numbers, over-long context), `IsAuth`
  (401), `IsUnprocessable` (422), `IsRateLimit` (429), `IsOverloaded` (529),
  `IsServer` (any 5xx).
- `*jev.ConnectionError` / `*jev.TimeoutError`: transport-level, both `Unwrap`
  the underlying error.
- Client-side validation (empty questions, bad criteria counts, bad images,
  duplicate refs) returns plain `fmt.Errorf` errors before any HTTP call —
  never `*APIError`. Check `err` first, then `errors.As`.

Status map: 400 bad request, 401 auth, 413 too large, 415 bad
`Content-Encoding`, 422 validation (field-level detail), 429 rate limit
(back off; `RetryAfter()` parses `Retry-After`), 529 overloaded.

## Retries

| Field | Default | Meaning |
|---|---|---|
| `MaxRetries` | 2 | retries after the first attempt; 0 disables |
| `BackoffInitial` / `BackoffMax` | 500ms / 5s | exponential backoff bounds (doubling) |
| `BackoffJitter` | 0.25 | ± fraction applied to each backoff |
| `HTTPStatuses` | 408, 429, 500–599 | response statuses worth retrying |
| `RespectRetryAfter` | true | sleep `Retry-After` instead of backoff when present |
| `RetryConnection` / `RetryTimeout` | true / true | retry transport failures / timeouts |
| `Timeout` | 30s | per-attempt timeout; ≤0 means none |

```go
// Bigger budget on the client:
client, err := jev.New(jev.WithRetry(&jev.RetryPolicy{MaxRetries: 3}))
// Or turn retries off for one latency-sensitive call:
resp, err := client.SystemOne(ctx, state, questions,
    jev.WithRetryPolicy(&jev.RetryPolicy{}))
```

`jev.DefaultRetryPolicy()` returns the defaults above. Policies are cloned on
the way in, so the struct you pass is never shared.

## Not in v1

Multipart image upload (`part` assets) — v1 sends images as base64 JSON, which
costs ~33% extra body size toward the 32MiB limit. Multipart follows when an
image-heavy caller needs it. Gzip/zstd request compression likewise deferred.
