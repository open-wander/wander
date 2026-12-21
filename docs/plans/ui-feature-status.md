# Wander UI Feature Status

This inventory is based on Wander's current implementation. It does not use
later Nomad source as an implementation reference. Update it whenever a UI
route is added, removed, or materially changed. The authoritative release
scope and parity work list is the
[Wander 0.1.0 Revival Checklist](0.1.0-revival-checklist.md).

## Implemented for 0.1.0

- Jobs: live list and detail data, definition view, plan/run, stop/start,
  purge, parameterized-job dispatch, scaling endpoint, versions and revert,
  allocations, allocation-observed clients, Nomad-native services,
  deployments, and evaluations. Dispatch derives required and
  optional metadata and payload fields from the live job, uses the distinct
  `dispatch-job` capability, and can open slash-containing dispatched child
  IDs. The scale-confirmation dialog now displays live counts and can be
  dismissed by its close and cancel controls or Escape. Negative counts,
  successful mutation, ACL denial, and cluster rejection have regression
  coverage. The live Chromium smoke also verifies inclusive autoscaling
  minimum and maximum bounds and blocks out-of-range confirmation.
  Start, stop, run, and periodic-force confirmations close only after a
  successful response. Forbidden, missing, and unavailable outcomes retain
  namespace, region, and ACL scope, keep the dialog open with an accessible
  error toast, and do not expose backend response text.
  Existing-job definitions expose retained Job Spec variables and the live Full
  Definition, support plan/review and modify-index-protected submission, reject
  cross-job identity changes, and preserve the selected tab on full-page
  reloads. Version history uses the inherited semantic job difference response,
  reports added/edited/deleted change counts, and shows structured field,
  object, task-group, and task changes with available old/new values and
  annotations.
  Periodic and parameterized parents list their child jobs in a Job Launches
  section, and a child job links to its parent (#277). Service and system job
  pages offer Exec into a running task when the token has `alloc-exec` (#278).
  The job page shows each task group's update settings and links to the active
  deployment (#306).
- Allocations: live detail, files, logs, raw API data, restart/stop actions,
  and same-origin WebSocket exec. Aggregate and per-task resource samples
  refresh every three seconds while an allocation is running, preserve scope,
  stop at terminal state, and leave the rest of the Tasks view undisturbed.
  Exec preserves scoped `alloc-exec` denial,
  forwards terminal resize, distinguishes task completion, intentional
  disconnect, and connection loss, retains zero and non-zero exit codes, and
  reconnects without duplicating terminal input or exposing upstream errors.
  Since #262 the UI agent keeps a capped in-memory buffer of the samples it
  fetches for a watched allocation, and the page charts CPU and memory usage
  over time from it.
  Task URLs `/ui/allocations/{id}/{task}` and `/{task}/logs` are served; the
  task page shows the task's volume mounts, and the logs URL selects the task
  named in the path (#281). The logs tab and stream are refused without
  `read-logs` (#311). Task start and finish times and file modification times
  use local time (#318). A malformed or short allocation ID renders the styled
  not-found page (#320).
- Task groups: live scaling controls and task resources plus deterministically
  ordered volume requests and explicit normal/prestart/poststart/poststop and
  sidecar lifecycle states. Exact-group allocation history, validated status
  filters and sorting, scheduler health counts, and deterministic scaling-event
  history preserve namespace, region, and ACL scope and expose partial failures.
  The task-group page offers Exec into a running task (#278) and shows the
  group's update settings (#306).
- Clients: live list and detail data, drain, cancel drain, active allocation
  counts, allocation reservations against schedulable node capacity, scoped
  allocation filtering, host-volume detail, complete driver attributes, and
  dynamic metadata editing with truthful partial-failure states. Current host
  CPU, memory, disk, and uptime samples retain ACL and region scope; denied,
  unavailable, and empty samples remain distinct, and refresh every three
  seconds. The UI agent keeps a capped in-memory buffer of the host samples it
  fetches for a watched client, and the page charts CPU and memory usage over
  time from it, stating that the chart covers only the time the page was open;
  no history is invented. Drain controls cover default, custom,
  unlimited, and immediate strategies plus system-job, message, and
  cancellation-eligibility choices. The list and detail show the Wander
  version from the `wander.version` attribute (#301, #303).
- Services: live namespace-scoped list and registration detail routes, with
  links to their jobs, allocations, and clients. Job detail includes separate
  service and allocation-observed client tabs without implying scheduler
  eligibility. The services list, service detail, and job Services tab show
  the health-check status of each registration (#319).
- Search: live fuzzy-search results retain ACL token, namespace, and region
  scope; supported result groups and items are deterministic; links escape
  identifiers and retain applicable scope; and short, empty, no-match, and
  unavailable states remain distinct without exposing backend errors.
  Allocation results link by allocation ID (#316); task results link to the
  task group, because the fuzzy search API returns no allocation for a task.
- ACL settings: token validation, secure browser cookie handling, sign-in, and
  sign-out.
- Namespaces: live cluster reads and UI namespace selection. Namespace creation,
  editing, and deletion are not exposed in the 0.1 UI.
- Access control: the Nomad 1.6.5-compatible `/ui/access-control` overview and
  policy, token, and role routes provide live counts and complete clean-room
  CRUD/binding workflows. Earlier Wander top-level ACL paths remain aliases.
  With ACLs disabled these pages show an ACL-disabled notice (200) and refuse
  writes with 409 (#317).
- Variables: live reads plus create, update, and delete actions; cluster
  failures do not fall back to fabricated records or secrets. A live browser
  test covers the complete create/read/update/delete workflow across isolated
  namespaces, and the create form uses only namespaces visible from the live
  cluster. The workspace provides deterministic path-tree and list views,
  synchronized JSON/list editing, checked-write conflict handling, inherited
  validation, masked reveal/copy controls, and unsaved-change protection. Job
  detail and variable detail expose scoped relationships beneath the inherited
  `nomad/jobs/{jobID}` path without disclosing values in list or tree views.
- Deployments, evaluations, servers, CSI volumes/plugins, and topology: live
  read paths backed by the inherited cluster API. Job deployment/evaluation
  histories retain namespace, region, and ACL scope; use deterministic
  scheduler-index ordering; expose evaluation priority and placement failures;
  and link to their detail routes without masking API failures as empty data.
  The global evaluations list provides deterministic bounded pagination,
  selectable page sizes, truthful result counts, scoped detail links, and a
  separate compact polling view for the slide-out panel.
  Topology shows active allocation reservations against schedulable node
  capacity and identifies the selected region without inventing heartbeat
  data. Its clean-room topology graph restores the inherited Metrics,
  Allocation Status, Node Pool, Datacenter, Class, State, and Version controls;
  deterministic multi-datacenter/client ordering; scoped client/allocation
  selection; and accessible node-to-allocation edges with allocation-level
  job, task-group, status, and reservation detail. CPU and memory capacity
  tracks map visible allocation reservations proportionally against each
  client's full schedulable capacity without presenting reservations as load.
  The deployment page lists the health changes of its allocations, newest
  first (#306). Servers and the topology Version control show the Wander
  version of each node, sorted in version order (#303, #309).
- Host volumes (Wander extension, not in the Nomad 1.6.5 baseline): list and
  detail pages at `/ui/host-volumes` and `/ui/host-volumes/{id}` (#113), plus
  create, register, edit, delete or deregister, and claim deletion (#115).
- CSI volumes: live controller/node health, complete capability constraints,
  separate read and read/write allocation claim tables, and truthful denied,
  missing, and unavailable responses. CSI mutations remain inherited API/CLI
  operations and are not part of the Nomad 1.6.5 browser contract.

### Known gaps in implemented areas (2026-12-18)

An audit found baseline behaviour missing from areas listed above as
implemented. The [UI route parity matrix](ui-route-parity-matrix.md) records
each one against its row:

- Allocation task routes: `/ui/allocations/{id}/{task}` returns 404, and
  `/ui/allocations/{id}/{task}/logs` ignores the task in the path (issue #268).
  Closed by #281.
- Exec is reachable only from the allocation page, not from service or system
  job pages or the task-group page (issue #267). Closed by #278.
- Service and allocation pages do not show service health-check status
  (issue #266). The allocation page shows Nomad-provider checks, and #319
  added them to the services list, service detail, and job Services tab.
- Job overview shows child-job totals but not the Job Launches list of child
  jobs, and a child job's parent is not linked (issue #269). Closed by #277.
- No page shows a deployment's history log or the job's update-strategy
  settings; promote and fail exist on `/ui/deployments/{id}` (issue #270).
  Closed by #306.
- Baseline URLs `/ui/jobs/{id}@{namespace}/{group}`,
  `/ui/jobs/{id}@{namespace}/dispatch`, `/ui/csi`, `/ui/variables/var/*` and
  `/ui/variables/path/*` redirect to the matching Wander pages (#275).
  `/ui/optimize` redirects to `/ui/jobs` (#317).

### Open gaps after #322

- Host volume detail shows its created and modified times in UTC; the rest of
  the UI uses local time.
- The job, allocation, and client links in the service registration table on
  `/ui/services/{name}` do not carry namespace or region scope.
- [Global search parity](global-search-parity.md) has drifted on task
  results: it does not record that they link to the task group, or the
  allocation-ID links from #316.

## Required before the 0.1.0 release

This section records completed UI infrastructure gates. It does not establish
that feature parity is complete; outstanding parity and live defects are
tracked in the revival checklist.

Namespace and region selection is now request/browser scoped. URL selection
takes precedence over HTTP-only fallback cookies, all operational UI handlers
use isolated API-client configuration, and disposable-cluster tests prove two
browsers and a namespace-restricted ACL token cannot leak jobs between
namespaces. Unknown or inaccessible selections are rejected before they are
persisted. Links, HTMX requests, application fetches, log streams, and exec
WebSockets now retain explicit URL scope even when a browser has no selection
cookie. The embedded-browser harness also federates disposable `global` and
`region-a` agents and verifies that switching regions forwards reads to the
remote job while preserving the selected region through navigation.

- [x] Verify a packaged release-format binary embeds this UI at `/ui/`,
  redirects `/` to `/ui/`, and requires no separate UI server or asset
  download. The Darwin ARM64 archive passed locally on 2026-10-18, including
  the inherited UI-disable configuration; CI now repeats the archive metadata
  check for every target and the runtime check for Linux AMD64.
- [x] Remove remaining unreachable prototype data generators and their legacy
  mock-only tests, or isolate fixtures strictly inside test packages.
- [x] Add API-backed handler and route tests that assert real success, empty,
  unavailable, and permission-denied states without assuming fabricated
  records exist. `TestJobsRouteAPIStates` covers the four rendering states
  against an HTTP API transport, while the live browser and ACL suites cover
  those states against disposable Wander agents.
- [x] Replace invented timestamps in deployment, CSI, and topology views with
  an explicit `Unknown` value where the inherited API exposes no timestamp.
- [x] Exercise the opt-in browser release suite (`WANDER_UI_E2E=1`) against a
  disposable Wander development cluster. On 2026-10-17 the harness built
  Wander, started a development cluster, registered a real `raw_exec` fixture,
  and passed the Chromium smoke checks for jobs, allocations, clients, servers,
  logs, and exec routes. Prototype-era specifications and visual baselines are
  explicitly retired from supported test commands.
- [x] Run the embedded UI under the inherited content security policy with
  browser error capture across jobs, allocations, clients, servers, topology,
  variables, CSI, deployments, evaluations, settings, logs, exec, and job
  submission routes.
- [x] Run the opt-in live link crawler (`WANDER_UI_LINK_CHECK=1`) against that
  cluster without modifying its state. The 2026-10-17 crawl covered 22 pages,
  39 links, and 198 asset references with no broken links or missing assets.
- [x] Verify all visible mutating controls against a disposable ACL-enabled
  cluster, including denial paths. The automated `TestACLMutations` release
  gate covers client eligibility/drain/cancel, allocation restart/stop,
  variable create/update/delete, policy update/delete, and deployment
  promote/fail, parameterized-job dispatch, and job purge. Job stop and token
  sign-in/sign-out were also exercised in the 2026-10-18 live audit. Namespace
  selection changes UI context only and is not a cluster mutation.
- [x] Verify logs and exec with a real running allocation over HTTPS/WSS. The
  automated `TestTLSTransports` gate reads live SSE output over HTTPS and runs
  a shell command to completion over WSS.
- [x] Complete keyboard-only and basic screen-reader navigation checks. The
  browser release suite checks landmarks, control names, form labels, unique
  IDs, and keyboard-only navigation.
- [x] Restore CSI plugin detail and allocation routes with live controller/node
  health, provider/version, allocation metadata and allocated resources,
  filtering, sorting, pagination, and truthful backend errors.

## Post-0.1 feature backlog

These are unimplemented capabilities. The
[UI route parity matrix](ui-route-parity-matrix.md) determines whether each is
an inherited 0.1.0 requirement or a post-0.1 enhancement; this list must not
be used to defer baseline behavior without explicit approval:

- Richer job allocation filtering, sorting, and task expansion.
- Additional job/client filters, columns, charts, eligibility analysis, and
  detail panels.
- Consistent copy controls and improved relative time display. The applicable
  Nomad 1.6.5 global keyboard shortcuts are restored and verified; their
  compatibility evidence is tracked in the revival checklist.
- Additional authentication methods beyond the Nomad 1.6.5 behavior contract.
  Configured OIDC browser sign-in is required before 0.1.0; no separate
  interactive JWT action was observed in the approved baseline capture.
  2026-12-18: configured OIDC browser sign-in has since been restored on
  `/ui/settings/tokens`; the matrix records it as Ready.
- Complete dark-mode coverage and add a persisted system/light/dark theme
  selector. Some components already contain dark-mode utility classes, but the
  0.1.0 shell does not currently expose or claim a complete dark theme. The
  implementation scope and acceptance criteria are recorded in
  [Wander UI Dark Mode](dark-mode.md).

## Removed prototype behavior

The following behavior must not be restored as production fallback behavior:

- invented jobs, clients, namespaces, policies, variables, or secrets;
- hard-coded job specifications and task groups presented as cluster data;
- generated evaluation IDs returned as though a job submission succeeded;
- static sample allocation logs presented as live logs;
- fabricated resource histories or timestamps.

If a cluster/API capability is unavailable, the UI must show an empty,
unsupported, or error state. A future implementation should be backed by real
cluster data and covered by handler and browser tests.
