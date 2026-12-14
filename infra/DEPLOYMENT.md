# Production deployment planning

HeyBlog production releases remain operator-controlled. The repository does not expose a deployment
webhook or automatically mutate the production host after a successful build.

The read-only planner verifies the exact release before an operator considers deployment:

- the release is the current `origin/main` commit and advances the deployed commit;
- the exact SHA has a successful main-push CI run and workflow-triggered Container run;
- immutable API, Web, and Worker images exist in the configured registry;
- the production Compose configuration validates with the candidate tag;
- API, Web, Worker, Redis, PostgreSQL, and the public Web build are healthy;
- an online Worker has a recent heartbeat for the deployed commit and is neither mixed-version nor
  draining;
- database migration and production configuration changes are reported and block routine deployment.

The planner does not pull images, update the production environment file, recreate containers, run
migrations, create backups, or roll back a release.

## Local configuration

Copy `infra/production-deploy.example.json` to
`~/.config/heyblog/production-deploy.json`, keep it outside the repository, and restrict it to the
local operator. The file contains connection metadata rather than service secrets; SSH credentials
remain in the referenced identity file or SSH agent. An alternate path can be selected with
`HEYBLOG_PRODUCTION_CONFIG` or `--config`.

All remote paths and identifiers are validated before they reach SSH. The production probe runs
through non-interactive `sudo`, reads only the configured Compose/env files, validates Compose,
inspects containers, queries the Goose migration version through the local PostgreSQL administrator,
queries the existing Worker heartbeat table, and checks registry manifests. It never prints the
production environment file.

## Commands

Inspect the currently deployed service:

```sh
mise run production:status
```

Plan the current main release:

```sh
mise run production:plan
```

Plan an explicitly reviewed SHA. It must still equal current `origin/main`:

```sh
mise run production:plan -- <40-character-sha>
```

For a machine-readable report, invoke the underlying CLI:

```sh
node scripts/production-deploy.mjs plan --release origin/main --json
```

`READY` means the routine release inputs are present and no migration or production configuration
delta was detected. `BLOCKED` is intentionally fail-closed. Migration/configuration changes require
a separate rehearsal, backup decision, and reviewed deployment procedure; rerunning the planner does
not override those requirements.
