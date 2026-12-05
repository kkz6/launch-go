# Laravel Go comparison and improvements

Reviewed 5 December 2026 against `laravel/go` branch `0.x`, commit
`6dd8bd22b9d335e55b190aa16f3271e73c97cd25`.

## Scope and source

The linked repository is the application skeleton. Its `go.mod` depends on
`go.laravel.com v0.2.0` and specifies Go 1.27. This review compares the skeleton's
bootstrap, services, routes, factories, and testing conventions; it is not an
audit of every implementation inside the separate framework dependency.

The 61 text/source files were saved under `references/laravel-go` in the
original project workspace; that reference snapshot is not part of this PR. Git clone failed because shell DNS access is blocked;
the snapshot was retrieved through GitHub at the pinned commit. Two binary
assets (favicon and background image) were omitted. This is a source snapshot,
not a Git checkout. All saved files match their upstream Git blob hashes.
No framework dependency was added to Launch Go.

Primary references:

- [Application setup](https://github.com/laravel/go/blob/6dd8bd22b9d335e55b190aa16f3271e73c97cd25/bootstrap/app.go)
- [Typed services](https://github.com/laravel/go/blob/6dd8bd22b9d335e55b190aa16f3271e73c97cd25/services/services.go)
- [Shared test setup](https://github.com/laravel/go/blob/6dd8bd22b9d335e55b190aa16f3271e73c97cd25/tests/tests.go)
- [HTTP feature test](https://github.com/laravel/go/blob/6dd8bd22b9d335e55b190aa16f3271e73c97cd25/tests/feature/api_test.go)
- [Testing conventions](https://github.com/laravel/go/blob/6dd8bd22b9d335e55b190aa16f3271e73c97cd25/.agents/skills/testing-laravel-go-apps/SKILL.md)
- [Factory example](https://github.com/laravel/go/blob/6dd8bd22b9d335e55b190aa16f3271e73c97cd25/database/factories/user.go)

## Comparison

| Area | Laravel Go pattern | Launch Go finding and decision |
| --- | --- | --- |
| Bootstrap | One `bootstrap.Options()` connects routes, services, jobs, migrations, and listeners | Launch already has typed builders and shared `internal/bootstrap/modules.Workloads`. Preserve that existing work. Avoid a reflective container or directory renaming exercise. |
| Services | A typed services struct built for the app | Keep explicit dependencies and small interfaces at external boundaries. Module registries are useful for this application's size; eliminating them wholesale would add migration risk without clear benefit. |
| HTTP handlers | Short typed request handlers and explicit route registration | `internal/pkg/fiber` already offers `Request`, `Bind`, and CRUD adapters. Use those for ordinary endpoints, retaining bespoke handlers where response/error semantics differ. |
| Feature tests | Shared client with app setup, real HTTP requests, isolated database | Added `tests/testapp` and adopted it in actual device module route tests. No mock query builder or fake request identity is required. |
| Side effects | Subsystem fakes scoped to the test application | Keep the existing task fake; use injected transports for HTTP retry tests. Longer term, make queue/mail/broadcast fakes consistent across modules. |
| Time | Time travel rather than real delays | Added virtual-time retry tests and converted existing cancellation/backoff checks to `testing/synctest`. |
| Database | Isolated test state and factories | Added an isolated SQLite helper. Keep PostgreSQL migration and concurrency tests; SQLite cannot substitute for them. Introduce factories for repeated domain graphs when migrating additional modules. |
| Test intent | Assert response, database state, and dispatched effects | Device route tests now assert persisted code hashes, polling state, invalid-input rejection without side effects, and opaque responses for unknown codes. Existing deeper device-handler security tests remain. |

## Implemented changes

1. **One retry implementation per public variant.** `retry.DoWithAttempts` wraps
   `Do`; `httpclient.Retry` wraps `RetryWithResult`. This removes duplicated
   backoff, cancellation, and callback loops without changing their signatures.
   The generic retry and HTTP retry engines remain separate because their
   defaults, delay calculations, and retry predicates differ.
2. **Correct HTTP response ownership.** Close intermediate responses when
   retrying, but return the final response with its body open for the caller.
   Previously an exhausted 503 could become a body-read error and lose the
   provider's diagnostic payload. Send and close the original request body on
   the first attempt, recreating it only for retries.
3. **Cancellation and wrapped errors.** Check cancellation before running an
   HTTP retry callback, and recognize wrapped `HTTPError` values with
   `errors.As`. Non-retryable statuses remain non-retryable.
4. **Reusable HTTP/database test setup.** `tests/testapp` centralizes production
   error handling, JSON encoding/decoding, response cleanup, status/field
   assertions, and per-test database cleanup. It intentionally does not pretend
   to bootstrap the entire application or provide Laravel's transaction-based
   RefreshDatabase behavior.
5. **Behavior-focused regressions.** Transport tests cover replayable and
   one-shot bodies, original-body cleanup, exhausted responses, failed replay,
   wrapped errors, cancellation, and virtual-time backoff. Device tests go
   through production route registration and assert real database changes.
6. **Test commands and guidance.** Added `make test-race`, `make test-shuffle`,
   `TEST_PACKAGES`, and `TEST_FLAGS`. Corrected the test documentation: running
   only `./tests/...` misses most application tests. Existing CI already has
   race and PostgreSQL migration jobs, so no duplicate workflow was added.

## Recommended next architectural work

Prioritize **application-scoped middleware dependencies**. `team.go`, `can.go`,
and `subscription.go` hold package-level mutable state initialized during
bootstrap. `Can` also passes through when no gate is initialized. That makes an
isolated full-application feature fixture harder to construct reliably and can
hide authorization mistakes in incompletely configured tests. Move these to
constructors that capture a membership cache, gate, and subscription reader;
wire one set per application and cover missing setup explicitly. This crosses
bootstrap and authentication files with existing uncommitted changes, so it is
not bundled into this focused change.

Then migrate tenant-sensitive CRUD tests module by module, beginning with auth,
server, and site. Use real repositories plus small reusable factories, fake
network/queue/SSH boundaries, and assert forbidden/cross-team cases as well as
successful writes. Keep real protocol integration tests separately runnable.
Do not replace working Fiber/GORM/Asynq components just to match the skeleton.

## Validation

- Focused tests pass, including race detection and randomized order, for
  `internal/pkg/retry`, `internal/pkg/httpclient`, `internal/modules/auth`, and
  `tests/testapp`.
- Running the new HTTP regression tests against the pre-change source using a
  Go overlay reproduced unreadable final bodies, missing wrapped-error
  detection, and execution of already-cancelled callbacks. The patched source
  passes those regressions.
- The full `go test ./...` run passed 102 packages. It could not pass as a whole:
  existing tests using HTTP/Redis/SSH servers cannot bind loopback sockets in
  this environment. It also exposed an unrelated file-delete assertion in the original working
  tree; that local change is excluded from this PR.
- PostgreSQL integration was not exercised locally; no disposable DSN was
  supplied. Run the existing CI checks before merging.

## ORM cleanup follow-up

The first ORM pass keeps GORM and all public repository signatures. `Base` and
`Query` now delegate lookup, list, count, existence, and error handling to the
existing scope helpers. The DNS record lookup uses the same helper while
retaining its domain predicate. This removes 193 net lines of production code
across three files; no new repository abstraction or dependency was introduced.

All three pagination entry points share one implementation. Query terminal
operations use a fresh GORM session: calling `First`, `Count`, `Pluck`, or
`Paginate` no longer changes later reads from that query. Pagination ignores
existing limit/offset for its total and applies the requested page on a clone.
The fluent paginator now uses the package defaults (page 1, size 10, cap 100).
Builder methods such as `Where` still mutate the wrapper; this change does not
make query builders immutable or safe for concurrent mutation.

Regression tests use a real isolated database to cover tenant and domain
boundaries, soft deletion, default/extra preloads, zero-value writes,
transaction rollback, cancellation, pagination, and blocked unscoped writes.
The query-reuse and pagination tests fail against the original source and pass
with the cleanup. Repository/downstream service tests pass with race detection
and shuffled order. A compile-only test run checks every application package;
it does not execute the full socket-dependent suite or PostgreSQL integration.

For subsequent ORM changes, prefer these existing helpers for common reads and
plain GORM for domain-specific queries. Keep raw GORM not-found versus optional
lookup versus HTTP-mapped lookup semantics explicit. Avoid replacing `Save`
with `Updates` globally: their insert fallback, zero-value, association, and
hook behavior differ and require a separate application-specific review.

## Deeper ORM review

This pass traces repository calls into services on current `main`, rather than
judging file layout alone. The priorities below distinguish measured redundant
queries from concurrency risks inferred from the current read/write sequence.

### Additional changes included

- `DomainProviderRepository.FindByTeamWithDomainCount` now computes counts in
  SQL. The old implementation loaded every domain solely to call `len`, while
  its only application caller builds a DTO containing the count. The new path
  runs one database query and leaves the unused Domains relation unloaded.
- `DomainService.GetDomainPage` reuses the authorized domain's ordered Records
  preload. It previously loaded the domain/provider/records again through
  `GetDomainRecords`, then fetched records once more. A populated fixture drops
  from seven SELECTs to three. `GetDomainRecords` also reuses its existing
  preload, removing its fourth SELECT. Returned DTOs, record ordering,
  nameservers, and cross-team denial are covered by regression tests.

### Prioritized next changes

| Priority | Location and finding | Smallest useful change | Validation needed |
| --- | --- | --- | --- |
| High | `internal/pkg/repository/base.go`, `Base.Update`, uses whole-model `Save`; `server/services/server_service.go`, `UpdateServer`, loads a server, changes a few settings, then saves everything. | Add a domain-specific settings update with an explicit field map and ownership predicate. A stale request should not overwrite a worker's status or other request's settings. Avoid changing generic Save semantics globally. | Interleave a status update between read and settings write; check status survives, false/empty values persist, and a deleted row is not recreated. This is a code-path risk, not a reproduced production incident. |
| High | `dns/services/domain_service.go`, `buildAndDispatchDomain`, calls `GetNameservers` inside a DB transaction and logs/continues after individual insert errors. | Fetch nameservers before opening the transaction. Decide explicitly whether NS insertion is atomic or best-effort; PostgreSQL marks a transaction failed after a statement error unless rolled back to a savepoint. | Provider timeout leaves no open transaction; an NS insert failure follows the documented policy; run this against PostgreSQL. Preserve the existing external-domain compensation. |
| Medium | `server/repositories/server_repository.go`, `FindAllByTeamPaginated`, orders only by `created_at`. | Add a unique `id` tie-breaker to page ordering. Keep cursor pagination as a separate decision if large offsets become measurable. | Multiple servers sharing a timestamp appear exactly once across adjacent pages on a stable dataset. Offset pagination still cannot promise a stable snapshot while rows are inserted/deleted. |
| Medium | `internal/pkg/repository/associations.go` duplicates transactional replacement and inserts one row per association. Backup create/update calls it. | Delegate the outer transaction to the existing WithTx helper, then use bounded batch inserts after verifying hooks and duplicate-key behavior. | Failure midway restores old associations; empty input clears them; rows for other backups survive; query count scales by batch, not item. |
| Medium | `internal/pkg/repository/installable.go`, `FindByServerPaginated`, retains its own uncapped pagination logic. No application call site was found in this checkout. | Route it through the shared paginator when adopting it, or remove it after checking external use. | Defaults, page cap, soft-delete behavior, preloads, and server ownership match the shared helpers. Lower urgency because no current call site was found. |
| Medium | `DomainRepository` preloads Provider/Records by default, and `DomainProviderRepository` preloads Domains for every inherited read, including mutation prechecks. | Move relation-heavy reads behind explicit detail/list methods as call sites are migrated. Keep preloads required by DTOs, especially domain record counts. | Add query-count assertions around representative read and write flows; avoid introducing lazy loading or changing API payloads. |

Existing protections worth retaining: parameterized predicates, allowlisted
sort configuration, explicit transaction-bound DNS repositories, and row locks
for team membership and Laravel feature updates. The remaining ID-only writes
are not by themselves proof of a tenant bypass: their service authorization
paths must be reviewed before labeling them vulnerabilities. Carrying the
ownership predicate into mutations provides useful defense in depth.

Recommended sequence: settings-specific partial writes, shorter DNS
transactions, deterministic pagination, then batched association replacement.
These changes improve correctness and database work without replacing the ORM
or expanding the generic repository API.
