# HeyBlog

## Applying these rules

- Read this file and each applicable `AGENTS.md` down to the target before editing.
  The nearest file refines its subtree. Check every affected owner for cross-module changes.
  Keep instructions, references and evidence inside the repository.
- Inspect the owning module's manifest, tasks, code and focused tests. For nontrivial work,
  state a short plan. Explain heuristics and their failure modes, and justify new dependencies
  before use. Continue authorized work after explaining. Ask only about unresolved decisions
  that materially affect correctness, ownership, scope or permission.
- Preserve unrelated changes and report them separately. Never read, modify or commit real
  `.env` files, credentials, tokens, secrets or production data. Keep commits to one Conventional
  Commit subject of at most 72 characters as enforced by `commitlint.config.cjs`.

## Ownership and sources

- `apps/api` owns business rules, authorization and data. `apps/web` owns rendering, browser
  state and same-origin forwarding. `apps/worker` schedules and executes work over HTTP.
  `apps/edge` executes bounded requests through provider adapters.
- Edit site Markdown and MDX in the repository's `contents/{blogs,docs,pages}` directories.
  Edit member records only in `heyblog/.github`. Export the committed `contents/members.json`
  as described in `CONTRIBUTING.md`. Commit `contents/members.json` and its source commit
  and SHA-256 digest in `contents/members.ref` together.
- Share transport in `packages/go/edgerequest`, internal task contracts in
  `packages/go/taskprotocol` and framework-neutral tooling in `packages/node/configs`.
  Introduce shared abstractions only for real cross-owner needs. Keep changes with their owner.
- Use root `mise.toml` and `mise.lock` for tools. `vars.project_version` is the sole release
  version, in X.Y.Z form with nonnegative JavaScript-safe integers. Omit package versions
  from workspace manifests. Use `go.work` and module manifests for dependencies.
  Root `go.mod` and `go.sum` are for repository tooling. Update lockfiles via their owners.
- Use `.yaml` exclusively for repository YAML and references. Edit source inputs, then run
  the owning generator. Never hand-edit generated outputs.
- Maintain project Skills only in `skills/` with relative links in `.agents/skills/`.
  Preserve downloaded skills and `.claude/skills/` installation links. Only downloaded
  third-party skills belong in `skills-lock.json`. Resolve activation and conflicts here
  or in module instructions. Use the same source files when automatic discovery is unavailable.
- When a module's ownership, structure, tools, dependencies, environment, commands, deployment
  or verification change, review its nearest guidance and update affected rules with the change.
  Add module guidance for new owners under `apps/` or `packages/`. Keep personal workflow
  preferences out of repository files and avoid repeating inherited rules.

## Implementation

- Make the smallest coherent change. Preserve behavior and contracts in refactors.
  For intentional API or schema changes, update consumers, specifications and tests together.
  Prefer a clean migration when compatibility is unnecessary. Keep SQL behind data access.
- Use types and existing library APIs directly. Parse untrusted input at the boundary.
  Fix type errors at their source and avoid unchecked assertions. Separate responsibilities
  where doing so simplifies ownership, testing or lifecycle.
- Compare meaning, sensitivity, lifecycle and defaults before introducing environment variables.
  Read runtime values only at each application's typed configuration boundary and inject them.
  Keep build inputs out of browser code and runtime secrets. Task and Compose definitions select
  scenario files. Templates list required values and intentional overrides only.
- Keep routine updates and toolchain synchronization in Renovate. Require dashboard approval
  for routine majors. Reserve Dependabot for security fixes, grouping patches and minors by
  ecosystem. Review security PRs first and check remaining changes before closing duplicates.
  Keep merges manual. Follow `CONTRIBUTING.md` for indirect fixes and reviewed, exact-version
  exceptions to the seven-day npm release age.
- Preserve staged dependency checks and independent CI gates. Production scan failures block
  both dependency bots, main pushes and scheduled or manual runs. They warn on human PRs.
  Development and OSV scans only warn in CI. Keep `mise run security:osv` independent of offline
  verification and hooks. Update its targets and Dependabot directories when adding modules.
- Container publication requires a successful verified main SHA and builds all Web content
  from that commit. Update `latest` only for the current main head.
  Release compares each target with its last successful publication. Keep the verified SHA
  in reusable job names and update the history reader with any publication step renames.
  Require the Edge test and build in CI. Only deploy to an existing Makers project in Actions.
  Keep manual runs unpublished by default. Do not add publication queues, standalone workflow
  validators or actionlint suppressions.

## Verification

Use `mise tasks ls --all` and inspect `mise/tasks/*.toml` and module `mise.toml` for exact coverage.
Run module tasks as `mise run //<module-path>:<task>` from the root or `mise run :<task>` locally.
`mise run install` installs dependencies. `setup` also installs Git hooks.
Keep offline checks independent of network refreshes.

| Affected behavior | Required checks |
| --- | --- |
| Instructions, comments, formatting or low-risk equivalent edits only | Inspect the diff and verify affected references, links or formatting. Honor explicit checks. |
| One module | Run relevant existing tests, then its `:verify`. |
| Shared configuration, public contracts or multiple modules | Check affected modules and run `mise run verify`. |
| Database, auth, infrastructure or lifecycle | Add relevant integration, race, smoke or container tasks. |
| Dependency or security exposure | Add relevant security tasks. Network-backed scans require connectivity. |

- Cover new behavior and regression risks where existing tests leave gaps. Use browser or
  end-to-end checks when requested or lower-level evidence cannot establish correctness.
  Never weaken a test or gate to pass.
- Root `verify` runs checks, ordinary tests and builds. API race and integration tests are
  separate. Use `verify:full` when explicitly required or extended coverage is needed.
  It omits `//apps/edge:test`, so run it separately when affected.
- Investigate failures before relying on a gate. Fix task-caused failures and rerun affected
  checks. Report pre-existing or blocked checks with the command and first actionable cause.
  Continue independent work without claiming the failed gate passed. Summarize changed files,
  verification, remaining risks and follow-up.
