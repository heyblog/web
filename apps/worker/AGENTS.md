# Worker

- Register a fresh instance UUID per process. Own polling, fenced execution, heartbeats,
  first-hop API authorization, final result delivery and bounded graceful shutdown.
- Stop sending on protocol mismatch, failed authorization or unconfirmed leases. Never
  replay an uncertain send automatically. Keep signing, business decisions, feed parsing
  and database access in the API. Do not import `apps/api/internal`.
- Use `packages/go/taskprotocol` for DTOs and `packages/go/edgerequest` for safe transport.
  Only `internal/config` reads the runtime environment. Keep the shared worker bearer,
  Edge service tokens and non-secret build metadata separate. Report all invalid bindings
  by name and requirement without values. Never accept the API signing master key.
- Keep development trust scoped to the designated loopback executors. Use one
  `config.HealthAddress` for both the listener and `--healthcheck`.
- `--healthcheck` probes readiness. Liveness tests the process, readiness requires confirmed
  API contact. Preserve the bounded drain on SIGTERM/SIGINT. `:test` uses isolated HTTP
  servers and the race detector. `:verify` also checks and builds.
