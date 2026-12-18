# PRD: Job `secret` block

Source: issue #264. Owner decisions are marked **Decision** with their date.

**Decision (owner, 2026-12-18):** the block ships in 0.3.0, beside the
migration features, because a migrated job that uses it fails to parse today.

**Decision (owner, 2026-12-18):** this PRD covers the built-in `nomad` and
`vault` providers and custom provider plugins, so every job Nomad 2.1.1 runs
with a `secret` block runs on Wander.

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
  `artifact` `source` and `headers`, and task-level `service` tags.
- [ ] It stays literal in task `meta`, `template` `data` and `destination`,
  and group-level `service` tags, as in Nomad.
- [ ] A missing key or an undefined secret stays literal in `env`. In driver
  `config` it fails the task as unrecoverable with Nomad's `Unsupported
  attribute` message.
- [ ] Secrets do not become environment variables of their own and are not
  written under the task directory.

### US-005: Fetch lifecycle
**Description:** As a job author, I want secrets fetched once when my task
starts, before anything that uses them.

**Acceptance Criteria:**
- [ ] Each task fetches each of its secrets when it starts, after the `vault`
  block's login and before artifacts are downloaded. A job or group secret is
  fetched once per task.
- [ ] A task restart reuses the values it fetched. Nothing is watched or
  fetched again while the task runs.
- [ ] Values are held in memory only, and never reach client logs, task
  events or the API.

### US-006: `nomad` provider
**Description:** As a job author, I want to read Nomad Variables with my
task's identity.

**Acceptance Criteria:**
- [ ] `path` is the full variable path, read in `config.namespace`, which
  defaults to `default`, with the task's workload identity.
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
- [ ] A missing path leaves the task pending with the event
  `Template: Missing: vault.read(<path>)`. With the wrong engine, the task
  runs and its references stay literal.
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
  than its owner can write, so it is never listed or run. Nomad documents no
  such check.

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
  reuses them across restarts.
- FR-5: `${secret.<name>.<key>}` is replaced in task `env`, driver `config`,
  `artifact` and task service tags only.
- FR-6: `nomad` and `vault` providers wait while a secret is missing; a failed
  plugin fails the task.
- FR-7: Secret values never reach the job, the allocation API, the task
  directory, logs or events.

## 6. Non-goals

- Watching secrets or fetching them again while a task runs, which Nomad does
  not do.
- Interpolation in fields Nomad leaves literal.
- The group secret bug of Nomad 2.1.1 (US-001).
- Plugin protocols other than the documented `fingerprint` and `fetch`.

## 7. Technical considerations

- **Dependency:** this work starts after the Consul login work
  (`prds/backlog/prd-workload-identity-consul.md`) merges. It reuses that
  work's login retry loop, and both change `Task`, its conversion and the job
  diff.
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
- **Hook order:** the artifact hook runs before the vault hook today. Secrets
  are fetched after the Vault login and before artifacts, so the prestart
  order becomes vault, secrets, artifact, template. Artifacts stay before
  templates, which an existing test relies on. This changes existing jobs with
  both an `artifact` and a `vault` block: their artifacts now download only
  after the Vault login. The changelog says so.
- **Interpolation:**
  - Driver `config` treats `secret` as an object, so an unknown name is an
    error, while `env` and the other fields leave unknown references as text.
    The object is always present, even when empty, so an undefined secret
    gives `Unsupported attribute` rather than `Unknown variable`.
  - Secret values are kept in a map of their own in the task environment
    builder, used only for task `env`, driver `config`, artifact `source` and
    `headers`, and task service tags. Adding them to the general environment
    would leak them into task meta, template paths, volume mounts and script
    checks.
- **Client restart:** the client evaluates driver `config` again before it
  reattaches to a restored task, so a restored task needs its secrets. Wander
  fetches them again and never writes them to client state. If that fetch
  fails, the task keeps running. The client reattaches to it, records a task
  event naming the secret, and tries the fetch again before the task next
  restarts. A restart that still can't fetch behaves like a first start: the
  built-in providers wait, and a plugin failure fails the task. This stays a
  design note until the black-box run in section 9 shows what Nomad does.
- **Providers:**
  - The `nomad` and `vault` providers read the Nomad Variables API, through
    the client's in-memory task API connection that templates use, and Vault
    directly. They emit the template's `Missing` event text.
  - The template runner is not reused: it writes rendered files, keeps
    watching, and has one Nomad namespace per runner, while each secret has
    its own.
  - The Vault client gains a read method. The waiting loop is shared with the
    Vault and Consul logins.
- **Plugin runner:**
  - Before this work, a change with no behaviour change moves the dynamic
    host volume plugin runner and fingerprinter
    (`client/hostvolume/plugin.go`,
    `client/fingerprint/plugins_host_volume.go`) into a shared package.
    Existing tests pin the host volume behaviour.
  - Secrets plugins differ from host volume plugins in:
    - the working directory, `/` instead of the plugin directory;
    - the timeout signal, SIGTERM instead of SIGKILL;
    - no `PATH` in the environment;
    - standard error never shown;
    - the attribute key, `plugins.secrets.<name>.version` instead of
      `plugins.host_volume.version.<id>`;
    - the fingerprint output, which must also carry `"type": "secrets"`.
  - The protocols stay separate.
- **Security review:** before merge, this needs `norman secure` and a threat
  model covering:
  - secret values in logs, events, the API and client state;
  - a secret in an artifact URL reaching client logs and task events through
    a download error;
  - whether a plugin's `error` text is redacted of the secret's `env` values;
  - plugins running as the agent's user;
  - `host_volume_plugin_dir` set to `common_plugin_dir/secrets`, which runs
    the same files under both protocols;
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

These need a further black-box run against Nomad 2.1.1 before implementation:

- Whether a client restart keeps a running task's fetched secrets, or fetches
  them again (section 7 assumes a fetch).
- Whether changing a task's secrets is an in-place or a destructive update.
- Interpolation in `volume_mount`, `user`, template `source` and `identity`.
- Secrets in prestart, poststart and sidecar lifecycle tasks.
- The default of `client.common_plugin_dir`, and whether a reload fingerprints
  plugins again.
- Whether clients fingerprint secrets plugins again periodically, as they do
  host volume plugins every minute, or only at start and reload.
- Whether HCL1 job files accept the block. Nomad removed HCL1 before adding
  it, and Wander still parses HCL1.
