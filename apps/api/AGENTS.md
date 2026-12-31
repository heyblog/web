# API

Paths below are relative to `apps/api` unless they begin with `apps/`, `packages/` or `infra/`.

## Service boundaries

- The API owns domain rules, authorization, persistence, migrations and pool lifecycle. Other
  applications use HTTP DTOs. Keep module tools in the `go.mod` tool block.
- Compose dependencies in `internal/bootstrap`. Keep business operations, repositories, routes
  and tests with their feature under `internal/features`. Use `internal/platform` for shared
  mechanisms and `internal/infrastructure` for external resources. Keep `internal/domain`
  independent of HTTP and database implementations. Avoid generic forwarding layers.
- `internal/platform/config` alone discovers YAML policy and environment bindings. Preserve
  strict decoding, executable-relative lookup, fallbacks and production validation. Loading
  must not write files. Report all invalid bindings together in sorted order, naming variables
  and requirements without values or raw parser errors. Validate paired OAuth, Edge and COS
  inputs. Preserve the AWS default credential chain and validate explicit credential sets.
- Select SMTP or SES in configuration. Preserve typed message validation, cancellation,
  deadlines and delivery errors. Test with injected clients or isolated Mailpit only.

## HTTP and authority

- Define audience, method, path, DTOs, status, permissions, rate limits, deadlines and cancellation
  together. Register features explicitly in bootstrap. Gin handles middleware and routing,
  Huma handles typed operations. Keep OpenAPI development-only on direct port 10206.
  Use RegisterAuth (10006), RegisterWeb (10106), RegisterExternal (10201) and
  RegisterInternal (10206) explicitly. Reserve RegisterPrivate for Worker and health
  on direct 10206. Test the network listener and Nginx ingress route sets separately.
  Send Proof JWKS to External and Edge JWKS to Internal.
- Follow `internal/platform/httpapi/router.go` for Web, external, internal and health audiences.
  Keep Web tokens, user sessions, scoped API keys, worker and health bearers distinct.
  Internal network location and forwarded IPs confer no authority. Trust forwarded addresses
  only behind the configured production proxy. Keep health uncached and liveness independent
  of dependencies.
- Preserve typed expected failures and propagate request contexts to dependencies. Stop on
  failed middleware. Use the shared Gin/Huma error boundary to emit Problem Details once.
  Report failures once at their owner. Never expose SQL, internal addresses, secrets, provider
  payloads or stack traces. Separate public OAuth results from server errors in all delivery modes.

## Identity, review and ownership

- Distinguish `CurrentSession` for session/profile confirmation from `Current` for confirmed
  business access. Preserve rotating HttpOnly/SameSite sessions, monotonic auth versions,
  operation-specific invalidation, deletion cancellation and terminal anonymization.
  Pending-deletion accounts remain readable with management restricted.
- Serialize profile mutations on the account. Initial confirmation leaves the one-time
  username change available. Rotate the session on username change. Keep display names editable.
  Enforce timestamp revisions, pagination, role, scope and self-management restrictions.
- Bind sessions to their service and keep cookies host-only. SSO uses one-time Redis grants,
  S256 and state. Preserve the session family on refresh and revoke it on logout.
- OAuth uses single-use Redis state and the same public Auth callback for authorization and
  exchange. Keep verified GitHub primary email, binding identity checks and password fallback
  on unbinding. Use fresh server-verified BlogsClub profiles and exact normalized site addresses.
  Never store provider access tokens or issue challenges for BlogsClub verification.
- Password recovery includes verified active accounts without local passwords. Return uniform
  anonymous 204 responses for sent/skipped requests. Log typed outcomes and request IDs only.
  Email changes require new-mailbox verification and old-mailbox proof or reauthentication.
  Scope proofs to request and ownership generation. Recheck all current addresses and install
  proofs in the final transaction. These proofs cannot change site addresses.
- Machine-key management requires SYS_ADMIN. Serialize on the client, enforce audience, scope,
  expiry and active-key conflicts, and retain revoked/expired history. Deliver secrets once.
  Store only submission lookup digests, allow repeat queries and hide invalid credentials as missing.
- In `siteaudit`, keep permission, revision and merge decisions in services. Use business types
  and one `AuditTransaction`. Keep SQL, pgtype mapping and transaction lifecycle in repositories.
  Check status and revision before decoding locked snapshots. Freeze originals, version pending
  corrections, enforce taxonomy permissions, apply canonical writes atomically and notify after commit.
- Bind claims to applicant, site, exact canonical address and one-time proof. Reuse pending claims
  without issuing fresh proofs. Regenerate explicitly. Store digests only and recheck under lock
  after bounded public-target verification. Restrict applicant details and contact information.
- Editing and deferred recommendations require the current ownership generation. Approved
  address changes consume matching verified proof atomically. Use graph wrappers for existing
  friends and CREATE review for new targets. Forbid self-review, self-revocation and direct
  reassignment. Revocation verifies owner ID and revision and invalidates outstanding proofs
  and claims in the same transaction. Preserve historical events.

## Persistence and consistency

- Under the migration lock, validate `migration.baseline` before changing Goose history.
  Only fresh or marked current databases may proceed. Earlier lineages require export and
  restore to a fresh database with the old system retained for rollback. Keep cluster setup,
  non-superuser migration ownership and explicit runtime grants separate. See `infra/docker/initdb`.
- Migrate before opening runtime PostgreSQL/Redis connections. Inject one application pool
  with JIT disabled. Drain accepted writes and join restore work before closing the pool.
  Deployment health uses a direct connection probe. Only operators record verified off-host
  backups. Application exports must never update that status.
- The operation owns the transaction and rollback boundary. Keep pgx/Goose/sqlc, change
  query and migration sources in `internal/infrastructure/database` and regenerate via module
  tasks. Document schema objects with PostgreSQL comments and AGE properties on typed wrappers.
- Retain database-enforced identity, address, visibility, cycle and announcement lifecycle
  invariants. Preserve historical revisions and actor deletion handling. Only draft announcements
  may be physically deleted. Do not replace site visibility changes with hard deletion.
- `site_registry` owns URL identities and shared lifecycle; `blog` owns current BLOG profiles.
  Preserve parent IDs through promotion and demotion. Keep taxonomy, review history, ownership
  and monitoring in their domain schemas. Read physical tables directly.
  Maintain blog membership and immutable recovery snapshots atomically on classification changes.
- The authoritative friend graph is AGE `directory_graph`. Write through typed wrappers and
  synchronize SiteRef via triggers. Lock endpoints and check eligibility. Keep quick classification
  and URL validity independent of basic and friend review. Only blogs qualify for basic and friend
  review. Leaving BLOG for any classification, including URL_INVALID, archives and removes
  both edge directions atomically. Restoring a blog keeps its archived links for manual review
  and selection. Normalize earlier invalid-URL links when migrating or restoring backups.
- Taxonomy names are unique after trimming and case folding. Preserve display case, path roles,
  disabled references, merged IDs and historical TAG/LABEL aliases. Share the advisory lock
  across audit and management. New payloads use IDs and names.
- Invalidate graph and taxonomy generations in the writing transaction, including Cypher and
  restore wrappers where ordinary triggers cannot see AGE changes. Never serve stale graph
  snapshots after refresh failure. Keep caches derived and DTOs independent. Retain taxonomy
  locks and use one committed generation for counts and classifications. Read software counts afresh.

## Database backups

- `databasebackup` requires Web token and active SYS_ADMIN. Follow its `model.go`, `contract.go`
  and inventory tests for limits and supported schemas. Include the current schema and freeze
  older inventories. Verify the original manifest before shared inspection/restore conversions.
  Preserve historical JSON, exact bigint strings, Base64 bytes, identity backfills and graph history.
- Use an immutable bounded SHA-256 upload manifest. Only the API signs and completes private
  regional COS multipart uploads via the SDK. When COS is off, direct parts are development-only,
  production import is disabled and export remains available. Preserve transport-specific limits,
  bounded writers, checksum verification and atomic publication.
- Keep one API instance per staging namespace, durable Redis upload metadata and fail-closed
  transport changes. Reconcile validated bytes on restart and resume. Reset stale inspection
  state when local files disappear. Inspect and restore the same leased file. Retain recoverable
  COS objects until terminal state or expiry. Join writers and preparation before cleanup.
- Keep cleanup independent from restore success. Target exact object keys, versions, multipart
  IDs and local resources. Preserve retry intent, uncertainty windows, tombstones and dedicated
  prefix lifecycle policies. Never log payloads, signed URLs, local paths or raw provider errors.
- Export and inspection stay request-bound. Accepted restores run independently, exclude
  concurrent inspection and allow cancellation before commit. Preserve upload identity and
  report interrupted work as unknown on restart. Never replay automatically.
- Export every SYS_ADMIN and their authentication in version 2. On confirmed overwrite,
  retain all target SYS_ADMIN accounts and their credentials. Map one selected source administrator
  to the caller and restore the others, preferring retained identities on UUID matches.
  Check username, email and OAuth collisions before writing. Preserve independent backup state.
  Keep task initialization separately confirmed and transactional. Lock, validate and commit graph and table writes
  together via narrow SECURITY DEFINER functions and transaction-local guards. Preserve
  migrator TEMPORARY permission and deny direct runtime graph or unrestricted restore access.
- Exclude transient email requests and cancel related unfinished claims. Reset monitoring and
  runtime state, cancel unfinished tasks, disable schedules/configurations, force signing and
  revoke restored keys. Keep signing master material outside backups.

## Public reads and execution

- `publicview` composes narrow query interfaces. Preserve per-operation error and cache rules.
  Random selection includes warned VISIBLE sites, validates classification names and returns
  null for no match. Sitemap pages use bounded ascending UUID cursors, public visibility and
  source timestamps. Web owns URLs, XML and caching. Keep icon decoding bounded, ICO-safe and
  aspect/alpha preserving. Never upscale. Serve cached PNGs with digest ETags and safe failures.
- `sitestats` records primary retrievals before assembly and successful responses separately.
  Exclude metadata, auxiliary, management, import and outbound-resolution reads. Preserve
  atomic click/impression deduplication, bounded weighted batching and persistence of accepted
  writes despite cancellation. Metric failures cannot block public reads or outbound resolution.
  Never alter site profiles for counters.
- Only `monitoring` writes nullable health and scope. Reset sampling on address changes.
  Monitoring leaves content revision and update time intact. Approved content changes advance
  revision even for association-only edits. Preserve matching feed identities/history and
  update defaults atomically.
- `taskcenter` owns schedules, fenced leases, per-dispatch authorization and current signing
  policy. Disable worker routes without the shared bearer. Keep DTOs and pure scheduling in
  `packages/go/taskprotocol`. Require `task.manage` for task settings and SYS_ADMIN for keys
  or signing policy. Fail closed when required endpoints or keys are missing.
- Serve separate GET-only proof and Edge JWKS under `/.well-known/`. Use the configured
  HTTPS `API_PUBLIC_ORIGIN` for management checks. Verify service JWTs against current
  database keys and atomically consume pairing challenges and token IDs in shared Redis.
  Keep Edge credentials, pairing events and refresh status out of portable backups.
  Pair outside database locks and recheck revision and key before saving. Keep retired
  keys execution-only and serialize consumption with revocation.
- Initialize a development signing master only after migrations and only when existing
  private keys do not require recovery. Never overwrite the local key. Require explicit
  production configuration. Exclude mock-only skips before sampling and schedule retries.
- Keep ES256 signing and encrypted keys in the API. Persist attempt identity and reauthorize
  every hop. `apps/edge` owns target DNS and follows redirects with fresh API permits.
  `packages/go/edgerequest` verifies the returned path and preserves header bytes. Never forward service tokens. Queue HTTP FILE/META checks with
  applicant-only progress. DNS TXT remains synchronous.

## Verification

- The opt-in `integration,scale` tests in `internal/integration` exercise the full Worker
  and local Edge path. Use the command in `README.md` with isolated targets and DNS.

- Use `:test` for ordinary Go tests. `:verify` includes sqlc checks, formatting, lint,
  race-enabled tests and build. Use `:security` for affected vulnerability checks.
- Run `:test:integration` for database semantics and affected infrastructure, including restore
  transactions. Preserve isolation, ordering and cleanup. Compilation alone cannot verify them.
  Exercise HTTP guards, methods, statuses, headers and DTOs at their real boundary.
- Demo seeds target only the fixed local development Compose project after migration.
  Preserve repeat-import edits and atomic collision rollback. Validate dataset changes with
  `TestDemoSeed` in integration and importer changes with ShellCheck.

## Site maintenance

- Keep maintenance previews read-only and route changes through the shared
  `site-checks/preview` and `site-checks/apply` operations. Preserve historical
  decision digests, receipts and retries when adding actions.
- Free edits require manual confirmation, a reason, fresh site and graph
  versions, and both INTERNAL `site_check.write` and `site_check.edit` scopes.
  Never grant edit implicitly or allow it through automatic batch decisions.
