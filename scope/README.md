# scope

`scope` is Kit's single identity mechanism: hierarchical, self-describing
resource paths shared by every subsystem. One value names the owner, the
resource, and every parent in between, built once per request, threaded
everywhere, instead of re-derived per call site.

```go
s := scope.ForUser("u1").Enter(scope.KeyApp, "a1").Enter(scope.KeyAgent, "support")
// "user=u1/app=a1/agent=support/"
user, _ := s.Get(scope.KeyUser) // "u1"
err := s.Require(scope.KeyUser, scope.KeyApp, scope.KeyAgent, scope.KeySession) // missing session → error
```

Segment names are a distinct type (`scope.Segment`) with constants (`scope.KeyUser`, `scope.KeyApp`, `scope.KeyAgent`,
`scope.KeySession`). Never bare strings. Custom levels stay possible via `scope.Segment("...")`, but cross-subsystem identity sticks to the frozen four.

## Roots

* `ForUser(userID)`: the root of all user-owned data. Always exists; every user-owned path starts here, including a user's own record (stored under itself).
* `Root()`: ownerless globals only: catalogs, allowlists, templates. Everything else roots at a user.

## Vocabulary (frozen)

`user → app → agent → session`, each `type=id`, `/`-separated, always
ending in `/`. IDs never contain `/` (the separator is reserved so stores
can tell direct children apart from descendants by counting segments).
Runtimes validate what they require and fail closed on what's missing.
`adkruntime` requires all four.

## Use

* **Key paths** for app-side stores: `prefix + resource type` addresses rows, projections, subscriptions. (Ported from Apliq's `datastore.Scope` pattern; Kit has no store layer, persistence stays app-side.)
* **Runtimes** validate identity from it: the thread binding, billing key, and redispatch lookup derive from the same value.
* **HTTP mounts** derive it once per request (user from the stamped request identity, the rest from path params) and hand the built `Scope` down instead of `(userID, appID, …)` string tuples.

## Not

* No enforcement of vocabulary in the type itself: `Enter` accepts any `type=id`. `Require` is the opt-in check; frozen names are convention, enforced at the subsystem boundary that needs them.
* No credential handling: no cookies, no JWT, no user objects. Identity *resolution* (request → userID string) stays a one-line app closure; `Scope` starts where that string begins.
* No store: `Scope` builds key paths, it doesn't read or write them.
