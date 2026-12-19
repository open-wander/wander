# AGENTS.md

Instructions for coding agents working in this repository. Read them before
changing anything.

## What this is

Wander is a workload orchestrator that continues the MPL-2.0 part of HashiCorp
Nomad 1.6.5 and has been developed independently since. Servers, clients, the
HTTP API, the `api` Go package, the CLI and the web UI (`ui/`, Go templates
with templ and htmx) all live here.

## Clean-room rule

This rule is not negotiable. It is set out in [CONTRIBUTING.md](CONTRIBUTING.md)
and [docs/plans/license-safe-parity-method.md](docs/plans/license-safe-parity-method.md).

- Never read, fetch or use source, tests, patches, changelogs, advisories or
  documentation from Nomad releases after 1.6.5, or from Nomad Enterprise. That
  includes the later `api` package and the Terraform provider source.
- Public HashiCorp documentation is interface evidence only: names, fields,
  status codes. Black-box observation of an official binary is allowed.
- Bug and security fixes are written independently, even when Nomad has fixed
  the same bug.
- Record the evidence for a new behaviour (documentation URL, observation, or
  Wander requirement) in the pull request.

## Layout

| Path | Contents |
|---|---|
| `nomad/` | Server: RPC endpoints, Raft FSM, plan applier, leader. `nomad/state` is the state store; `nomad/structs` the shared types |
| `client/` | Client agent, allocation and task runners, host volumes |
| `scheduler/` | Schedulers and feasibility checks |
| `command/` | CLI commands; `command/agent` is the agent and the HTTP API |
| `api/` | Public Go API client (its own module) |
| `ui/` | Web UI (templ templates, handlers, Playwright tests in `ui/tests`) |
| `integration/` | Multi-node integration tests (build tag `integration`, its own module) |
| `docs/` | Operator docs, compatibility contracts, licence records |
| `.changelog/` | One release note file per pull request |
| `prds/` | Planning: PRDs and task state for the norman workflow |

## Commands

- Build: `make dev` (binary in `bin/`), or `go build ./...`
- Test: `go test ./<package>/...` for the package you changed. The full suite is
  slow; run it in CI, not locally.
- Lint: `go vet ./...` and `ci/gosec.sh` (gosec over the whole repository; HIGH
  and MEDIUM findings fail CI).
- Generated code: after changing types in `nomad/structs`, run
  `make generate-structs`. After changing `.templ` files, run
  `go tool templ generate -path ui`. `make all-tools` runs every generator and
  then every lint and sync check.
- Development tools are pinned with `tool` directives: templ in `go.mod`, the
  rest in the modules under `tools/`. Make targets run them with `go tool`;
  nothing needs installing.
- Integration tests: `make integration-test` (needs Docker).

## Rules for changes

- Tests come with every behaviour change. Prefer table-driven tests. Never skip
  or delete a failing test; fix the cause.
- A change to Raft state or a new RPC that older servers do not understand
  needs a version gate: check `ServersMeetMinimumWanderVersion` (in
  `nomad/util.go`) before submitting it, and fail closed.
- New version gates read the Wander release only: `ServersMeetMinimumWanderVersion`
  for servers, the `wander.version` attribute for clients. Never gate on
  `ServersMeetMinimumVersion`, the `build` serf tag or `nomad.version`; those
  carry the Nomad API compatibility version, which is frozen at 1.6.5.
- Never put a task, phase or requirement number in a code comment.
- Code comments explain why, not what. British English in prose. No emojis.
- New dependencies must have an MPL-2.0-compatible licence.
- GitHub Actions are pinned to a full commit SHA with the version in a trailing
  comment.

## Commits and pull requests

- Conventional commits (`fix(server): ...`, `feat(client): ...`,
  `docs(prds): ...`). One `Signed-off-by` line per commit (`git commit -s`);
  the DCO check enforces it.
- Fill in every section of the pull request template, including Provenance and
  External references.
- A user-visible change adds `.changelog/<PR number>.txt` with a
  `release-note:<type>` block (`bug`, `improvement`, `feature`, `security`,
  `breaking-change`, `deprecation` or `note`), written as a plain statement of
  fact.
- Stage files by name. Never stage `prds/research/`, `ci/__pycache__/` or
  `.claude/`.
- Every change reaches `main` and `release/*` through a pull request. The
  pre-push hook (`make git-hooks`) refuses direct pushes to them. Fixes reach a
  release branch as backport pull requests.

## Releases

- Release notes come from `.changelog/`. Before running the release workflow,
  the entries must be under `## UNRELEASED` in `CHANGELOG.md` on the release
  branch; the workflow only renames that heading and bumps
  `version/version.go`.
- Release tags are `wander-vX.Y.Z`.

## Planning files

`prds/TASKS.md` is the task list for the norman workflow. Worker agents never
edit anything under `prds/`; the orchestrating session does.
