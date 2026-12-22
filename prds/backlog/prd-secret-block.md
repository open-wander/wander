# PRD: Job `secret` block

Source: issue #264. Owner decisions are marked **Decision** with their date.

**Decision (owner, 2026-12-18):** the block ships in 0.3.0, beside the
migration features, because a migrated job that uses it fails to parse today.

**Decision (owner, 2026-12-18):** this PRD covers the built-in `nomad` and
`vault` providers and custom provider plugins, so every job Nomad 2.1.1 runs
with a `secret` block runs on Wander.

**Decision (owner, 2026-12-21):** the client renews the leases of dynamic
`vault` secrets while the task runs, and revokes them with `sys/leases/revoke`
when the task stops for good. A refused revoke is logged and the lease runs to
its TTL. A lease that can no longer be renewed gives the task an event, and the
next task start fetches that secret again. Nomad 2.1.1 does neither (follow-up
of 2026-12-21 in `docs/plans/secret-block.md`).

**Decision (owner, 2026-12-22):** a plugin runs as the agent's user, so the
client drops from a secret's `env` the variables that could make the plugin
load the job author's code, with a task event naming them, and runs a secrets
plugin only when the file and its directory are owned by root or the agent's
user and the directory is not writable by group or others. A secrets plugin
directory nested with a host volume directory is not refused: a new volume's
directory is named after its generated ID, so no job can create a plugin
there.

## 1. Introduction

Today a Wander task gets a secret only through a `template` block, which
renders it into a file or an environment variable. Nomad 1.11.0 added a
`secret` block: the client fetches a secret when a task starts, and the task
specification uses its keys as `${secret.<name>.<key>}`, for example in an
artifact header or a driver argument. Providers read Nomad Variables, Vault,
or any store an operator wraps in a plugin.

For example, this job reads a Nomad Variable, a Vault secret, and a secret
from a plugin named `keystore`, installed on each client as
`secrets/keystore` in `client.common_plugin_dir`:

```hcl
job "web" {
  # A job secret is copied into every task of the job.
  secret "downloads" {
    provider = "nomad"
    path     = "nomad/jobs/web"
  }

  group "app" {
    task "server" {
      driver = "docker"

      vault {
        role = "web"
      }

      secret "db" {
        provider = "vault"
        path     = "secret/web/db"

        config {
          engine = "kv_v2"
        }
      }

      secret "registry" {
        provider = "keystore"
        path     = "registry/credentials"

        env {
          KEYSTORE_ADDR = "https://keystore.example.com"
        }
      }

      artifact {
        source = "https://downloads.example.com/web/assets.tar.gz"

        headers {
          Authorization = "Bearer ${secret.downloads.token}"
        }
      }

      config {
        image = "registry.example.com/web:1.0"

        auth {
          username = "${secret.registry.username}"
          password = "${secret.registry.password}"
        }
      }

      env {
        DB_PASSWORD = "${secret.db.password}"
      }
    }
  }
}
```

Wander refuses job files that contain the block with a parse error. Behaviour
follows Nomad 2.1.1, as documented and as observed in
`docs/plans/secret-block.md`, except where a criterion says **Difference from
Nomad**.

## 2. Goals

- Every job file that Nomad 2.1.1 accepts with a `secret` block parses,
  validates, schedules and runs on Wander with the same result.
- A task's secrets reach its environment, driver configuration, artifacts and
  services when it starts, from Nomad Variables, Vault, OpenBao or a plugin.
- Secret values never appear in the job, the allocation API, the task
  directory, client logs or task events.
- Group secrets work beside task secrets (US-001).

## 3. Clean-room boundary

The `secret` block appeared in Nomad after 1.6.5. Wander builds it clean-room
under `docs/plans/license-safe-parity-method.md`:

- Interface evidence comes from two sources only:
  - public documentation on developer.hashicorp.com: the `secret` block page,
    the secret provider plugin guide, the workload identity concepts page, the
    `vault` block page and the 1.11.x release notes;
  - black-box observation of the official Nomad 2.1.1 binary and Vault 2.2.2
    image, recorded 2026-12-17 in `docs/plans/secret-block.md`.
- Nobody working on this reads, fetches or uses source, tests, patches,
  changelogs or advisories from Nomad releases after 1.6.5, or from Nomad
  Enterprise. That includes the later `api` package and the Terraform
  provider source.
- A new compatibility matrix, `docs/compatibility/secret-block.json`, gains a
  row for every behaviour here, starting at `SB-B-001` and `SB-T-001`.
- Tests use synthetic data only.

## 4. User stories

### US-001: Job specification and API
**Description:** As a job author, I want to declare secrets in my job so that
a job written for Nomad runs unchanged.

**Acceptance Criteria:**
- [ ] `secret "<name>" { provider path config {} env {} }` parses in a job,
  a group and a task, in HCL2 and the JSON API.
- [ ] Tasks hold the secrets as `Secrets`, a list of `{Name, Provider, Path,
  Config, Env}`, in structs and in the `api` package. Jobs and groups have no
  `Secrets` field. One sent in JSON is dropped without an error or an
  unknown-field warning, as Nomad drops it, and a test covers both levels.
- [ ] Job and group blocks are copied into each task's list when HCL is
  parsed, by the CLI and by `/v1/jobs/parse`, in the order: the task's own
  secrets, the group's, the job's.
- [ ] **Difference from Nomad:** a task with secrets of its own also gets its
  group's secrets. Nomad 2.1.1 replaces the group's secrets with a second copy
  of the task's, and then refuses the job as a duplicate.
- [ ] `job inspect` and `job plan` show a task's secrets, and the job diff
  shows added, removed and changed secrets.

### US-002: Validation
**Description:** As a job author, I want a malformed `secret` block refused at
submission with Nomad's message.

**Acceptance Criteria:**
- [ ] These are refused with the texts recorded in the evidence:
  - no `provider`, or no `path`;
  - two secrets with one name in a task;
  - a name that does not match `^[a-zA-Z0-9_]{1,128}$`;
  - `config` with a custom provider;
  - `env` with `nomad` or `vault`;
  - the `vault` provider in a task without a `vault` block.
- [ ] An unknown provider name, an unknown `config` key and an unknown `vault`
  engine are accepted at submission, as in Nomad.
- [ ] A job with secrets is refused at register, plan, validate and revert
  until every server in the region runs 0.3.0, checked after the mutators run
  and failing closed, as for Consul identities. Scaling or dispatching such a
  job is refused the same way.

### US-003: Scheduling on clients with the provider
**Description:** As an operator, I want a job placed only on clients that have
the providers its tasks use.

**Acceptance Criteria:**
- [ ] At submission, the server adds the group constraint
  `${attr.plugins.secrets.<provider>.version} is_set` for every provider the
  group's tasks use, built-in providers included. It shows in `job inspect`.
- [ ] Clients fingerprint `plugins.secrets.nomad.version` and
  `plugins.secrets.vault.version` as `1.0.0`, and each custom plugin as
  `plugins.secrets.<name>.version` with the version it reports.
- [ ] A job whose provider no client has stays blocked with a placement
  failure naming the constraint.

### US-004: Interpolation
**Description:** As a job author, I want to use a secret's keys in my task's
settings so that the secret never has to be templated into a file first.

**Acceptance Criteria:**
- [ ] `${secret.<name>.<key>}` is replaced in task `env`, driver `config`,
  `artifact` `source`, `options` and `headers`, task-level `service` `tags`
  and `canary_tags`, and `volume_mount` `destination`.
- [ ] It stays literal in task `meta`, `service` `meta` and checks, `template`
  `data`, `source` and `destination`, `user`, identity `aud`, and group-level
  `service` tags, as in Nomad.
- [ ] A key with dots nests: the key `tls.crt` is `${secret.<name>.tls.crt}`.
- [ ] A value that is not a string uses Go's default formatting, and `null` is
  `<no value>`, as in Nomad.
- [ ] A missing key or an undefined secret stays literal in `env`. In driver
  `config` it fails the task as unrecoverable with Nomad's `Unsupported
  attribute` message, and in a task with no secrets with Nomad's `Unknown
  variable` message.
- [ ] Secrets do not become environment variables of their own and are not
  written under the task directory.

### US-005: Fetch lifecycle
**Description:** As a job author, I want secrets fetched once when my task
starts, before anything that uses them.

**Acceptance Criteria:**
- [ ] Each task fetches each of its secrets when it starts, after the `vault`
  block's login and before volume mounts and artifacts. A job or group secret
  is fetched once per task. A task's `nomad` and `vault` secrets are fetched
  at the same time.
- [ ] A task restart reuses the values it fetched, except a dynamic secret
  whose lease has ended, which it fetches again. Nothing is watched or fetched
  again while the task runs.
- [ ] The client keeps fetched values in memory. Values used in `env` or
  driver `config` are saved in client state with the task's other settings.
  Values never reach task events or the API, and reach the client log only in
  service tags logged at `TRACE` level.

### US-006: `nomad` provider
**Description:** As a job author, I want to read Nomad Variables with my
task's identity.

**Acceptance Criteria:**
- [ ] `path` is the full variable path, read in `config.namespace`, which
  defaults to the job's namespace, with the task's workload identity.
- [ ] The job's own variables are readable by default. Other paths need an ACL
  policy on the job.
- [ ] A missing or denied variable leaves the task pending with the event
  `Template: Missing: nomad.var.block(<path>@<namespace>.global)`, and the task
  starts once the variable appears or a policy allows it.

### US-007: `vault` provider
**Description:** As a job author, I want to read Vault or OpenBao KV secrets
with my task's Vault token.

**Acceptance Criteria:**
- [ ] The provider reads with the token from the task's `vault` block, after
  its workload identity login.
- [ ] `engine = "kv_v2"` reads both `<mount>/<path>` and
  `<mount>/data/<path>`; the default `kv` reads a version 1 mount.
- [ ] A missing or denied path leaves the task pending with the event
  `Template: Missing: vault.read(<path>)`. With the wrong engine, the task
  runs and references to the secret's keys stay literal; the default engine
  on a version 2 mount gives one key, `data`, holding the whole secret.
- [ ] A dynamic secret's lease is renewed while the task runs and revoked when
  the task stops for good (Decision, 2026-12-21).
- [ ] The same jobs work against OpenBao.

### US-008: Custom provider plugins
**Description:** As an operator, I want to give jobs secrets from stores
Wander does not support, through a plugin I install on each client.

**Acceptance Criteria:**
- [ ] The client agent accepts `client.common_plugin_dir`, and runs secrets
  plugins from its `secrets/` directory.
- [ ] Plugins run as the agent's user, in `/`, with an environment of only
  `CPI_OPERATION`, `NOMAD_JOB_ID`, `NOMAD_NAMESPACE` and the secret's `env`
  values. The operation is also the first argument.
- [ ] `fingerprint` runs at client start and reload, and a plugin is listed
  only when it prints `{"type": "secrets", "version": "<version>"}` with a
  valid version.
- [ ] `fetch <path>` reads `{"result": {...}}`, or an `error` field.
- [ ] A fetch that prints an error or invalid JSON, exits non-zero or runs
  longer than 60 seconds fails the task as unrecoverable, with the event texts
  recorded in the evidence. A plugin's standard error is not shown.
- [ ] **Wander decision:** a `fetch` that prints more than 1 MiB fails the task
  as unrecoverable. Nomad documents no limit.
- [ ] **Wander decision:** the fingerprinter skips a plugin that users other
  than its owner can write, so it is never listed or run. Nomad 2.1.1 lists
  and runs it. It also skips a plugin owned by anyone but root or the agent's
  user, and every plugin of a `secrets` directory owned by another user or
  writable by group or others.
- [ ] **Wander decision:** a secret's `env` never gives a plugin a variable
  that could make it, or a program it runs, load other code: loader, shell,
  language runtime and tool configuration variables. The task gets an event
  naming those dropped. Nomad documents no such filter.
- [ ] **Wander decision:** plugins are found as host volume plugins are, so
  symlinks and names starting with a dot are skipped, which Nomad 2.1.1 runs.
  Plugins named `nomad` or `vault` are never run; 2.1.1 runs them at
  fingerprint time but keeps its built-in providers.
- [ ] A secret's `env` is interpolated with the task environment, the
  built-in secrets and the plugin secrets before it. `CPI_OPERATION`,
  `NOMAD_JOB_ID` and `NOMAD_NAMESPACE` cannot be replaced by it.
- [ ] The built-in secrets are fetched first, then each plugin secret one at a
  time in the task's order.
- [ ] **Wander decision:** a plugin's `error` text has the secret's `env`
  values and the task's secret values redacted, and is cut to 256 bytes.
  2.1.1 shows it as printed.
- [ ] **Wander decision:** standard error is discarded unread. A plugin that
  wrote to it crashed the 2.1.1 client.
- [ ] **Wander decision:** the agent refuses to start when the secrets plugin
  directory is `host_volume_plugin_dir` or `host_volumes_dir`.

### US-009: Documentation and tests
**Description:** As an operator, I want to know how to use the block and how
Wander differs from Nomad.

**Acceptance Criteria:**
- [ ] An operations guide covers the block, both built-in providers, plugin
  installation and the protocol, failures, and the differences from Nomad.
- [ ] Every behaviour has a row in `docs/compatibility/secret-block.json` with
  a cited test.
- [ ] The integration suite runs a job that reads a Nomad Variable, a Vault
  secret and a plugin secret through `env`, driver `config` and an artifact
  header.
- [ ] Each PR adds `.changelog/<PR number>.txt` for its part. The providers
  PR notes that a job with both `artifact` and `vault` blocks now downloads its
  artifacts after the Vault login.

## 5. Functional requirements

- FR-1: Jobs, groups and tasks accept `secret` blocks in HCL2 and JSON, and
  parsing copies job and group secrets into every task.
- FR-2: Submission validates secrets with Nomad's rules and texts, and adds a
  plugin constraint for every provider used.
- FR-3: Clients fingerprint the built-in providers and every plugin in
  `client.common_plugin_dir/secrets/`.
- FR-4: A task fetches its secrets once at start, before artifacts, and
  reuses them across task restarts, except a dynamic secret whose lease has
  ended. Leases are renewed while the task runs and revoked when it stops.
- FR-5: `${secret.<name>.<key>}` is replaced in task `env`, driver `config`,
  `artifact`, task service tags and `volume_mount` `destination` only.
- FR-6: `nomad` and `vault` providers wait while a secret is missing; a failed
  plugin fails the task.
- FR-7: Secret values never reach the job, the allocation API, the task
  directory or events, and reach the client log only in service tags logged at
  `TRACE` level.

## 6. Non-goals

- Watching secrets or fetching them again while a task runs, which Nomad does
  not do.
- Interpolation in fields Nomad leaves literal.
- The group secret bug of Nomad 2.1.1 (US-001).
- Plugin protocols other than the documented `fingerprint` and `fetch`.

## 7. Technical considerations

- **Dependency:** this work starts after the Consul login work
  (`prds/backlog/prd-workload-identity-consul.md`) merges. Both change `Task`,
  its conversion and the job diff.
- **Delivery:** three PRs, each with its own tests, matrix rows and changelog:
  1. the job specification, validation and the version gate: US-001, US-002,
     and US-003's submission constraint, so jobs with secrets stay blocked
     until clients fingerprint their providers;
  2. the `nomad` and `vault` providers: their fingerprints, US-004 to US-007
     and the hook order;
  3. custom plugins: the plugin runner move, US-008, and the integration test
     in US-009.
- **Version gate:** `Task.Secrets` is new Raft state. As for Consul
  identities, a validator that runs after the mutators refuses a job with
  secrets at register, plan, validate and revert until every server in the
  region runs 0.3.0. It uses `ServersMeetMinimumWanderVersion` and fails
  closed. Scale and Dispatch check it too.
- **Parsing:**
  - Job and group blocks are copied into tasks the way jobspec2 copies the
    `vault` block, which gives Nomad's order without extra work. Each task
    gets its own copy.
  - jobspec2 discards the decode errors of group-level blocks today: a group
    `vault` block with a bad field loses its errors. This is fixed here, or
    `secret` errors would be lost the same way.
  - If HCL1 does not get the block, secret fixtures are left out of the test
    that compares HCL1 and HCL2 results.
  - The unknown-field warnings for JSON jobs (#286) must not flag `Secrets` on
    a job or group, which Nomad drops silently.
- **Hook order:** the volume and artifact hooks run before the vault hook
  today. Secrets are fetched after the Vault login and before volume mounts
  and artifacts, so the prestart order becomes vault, consul, secrets, volume,
  artifact, template. Artifacts stay before templates, which an existing test
  relies on. This changes existing jobs with both an `artifact` and a `vault`
  block: their artifacts now download only after the Vault login. The
  changelog says so.
- **Interpolation:**
  - Driver `config` treats `secret` as an object, so an unknown name is an
    error, while `env` and the other fields leave unknown references as text.
    A task with no secrets has no `secret` object, so a reference gives
    `Unknown variable`, as in Nomad.
  - Secret values are kept in a map of their own in the task environment,
    used by task `env`, driver `config` and a separate replace method that
    only the fields in US-004 call. The general replace method leaves them
    literal, so task meta, service meta and checks, template paths and every
    other field interpolated with the task environment never see them.
- **Client restart:** the client evaluates driver `config` again before it
  reattaches to a restored task, so a restored task needs its secrets. Wander
  fetches them again, as Nomad does. If that fetch waits, the task keeps
  running with a `Missing` event, and a task restart waits for the fetch.
  Unlike Nomad, a fetch that fails leaves the running task running, with one
  event, and is tried again with a backoff: every provider is handled the same
  way. The running task keeps its old dynamic credentials, whose leases are
  renewed until it exits and then revoked. The hook state holds lease IDs,
  never values.
- **Providers:**
  - The `nomad` and `vault` providers use consul-template's Nomad Variables
    and Vault lookups and client set, configured by the same helpers as
    templates, so paths, KV v2 handling, retries (`vault_retry`,
    `nomad_retry`) and the `Missing` event text are the template's. The
    Nomad Variables API is reached through the client's in-memory task API
    connection that templates use.
  - All of a task's lookups run in one watcher, so they are fetched at the
    same time, and secrets with the same lookup share it.
  - The template runner is not reused: it renders files, keeps watching, and
    has one Nomad namespace per runner, while each secret has its own.
  - Wander's Vault client gains no read method, and the identity login backoff
    is not reused.
- **Plugin runner:**
  - Discovery, lookup, running and version parsing of the dynamic host volume
    plugins move into `client/execplugin`, with no behaviour change. The
    fingerprinters share their logging and attribute cleanup in
    `client/fingerprint`. Existing tests pin the host volume behaviour.
  - Secrets plugins differ from host volume plugins in:
    - the working directory, `/` instead of the plugin directory;
    - the timeout signal, SIGTERM instead of SIGKILL, with SIGKILL a second
      later;
    - no `PATH` in the environment;
    - standard error discarded;
    - files others can write and the names `nomad` and `vault` skipped;
    - the attribute key, `plugins.secrets.<name>.version` instead of
      `plugins.host_volume.version.<id>`;
    - the fingerprint output, which must also carry `"type": "secrets"`.
  - The protocols stay separate: the secrets protocol is in
    `client/secretsplugin`.
  - The fingerprint runs up to 4 plugins at a time, so 32 slow plugins do not
    hold up a client start for half an hour.
- **Security review:** before merge, this needs `norman secure` and a threat
  model covering:
  - secret values in logs, events, the API and client state;
  - a secret in an artifact URL reaching client logs and task events through
    a download error;
  - a plugin's `error` text, which is redacted of the secret's `env` values
    and the task's secret values;
  - plugins running as the agent's user;
  - a secret's `env` that makes a plugin load the job author's code, which is
    filtered;
  - plugin files or their directory that someone other than root or the
    agent's user can replace, which are skipped;
  - `host_volume_plugin_dir` set to `common_plugin_dir/secrets`, which would
    run the same files under both protocols and is refused;
  - one job reading another job's variables or Vault paths;
  - secrets in service tags, which reach the service catalogue.

## 8. Success metrics

- The job files used for the evidence give the same results on Wander as on
  Nomad 2.1.1, apart from the group secret difference.
- No file in the allocation directory and no API response holds a secret
  value unless the job wrote it there.
- Every row this work adds to the compatibility matrix is resolved with a
  cited test.

## 9. Open questions

The black-box runs of 2026-12-19, 2026-12-20 and 2026-12-21 answered the
earlier questions: client restarts, job updates, interpolation in
`volume_mount`, `user`, template `source` and `identity`, lifecycle tasks, the
plugin directory, fingerprinting and the plugin protocol, and HCL1. The
results are in `docs/plans/secret-block.md`. Still not observed:

- Secrets in Connect sidecar tasks.
- The built-in `vault` provider against OpenBao.
