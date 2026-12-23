# Job `secret` Block

## Context

Nomad 1.11.0 added a `secret` block to the job specification. It fetches a
secret from a provider when a task starts and lets the task specification use
its keys as `${secret.<name>.<key>}`. Wander refuses job files that contain the
block with a parse error, so a job written for Nomad 2.1.1 that uses it cannot
run on Wander. Issue #264 asks for the block, and
`prds/backlog/prd-secret-block.md` turns it into user stories.

## Compatibility target

Job syntax, job JSON, validation, interpolation and provider behaviour match
Nomad 2.1.1, except where the PRD records a difference. Evidence follows the
[license-safe parity method](license-safe-parity-method.md): public
documentation and black-box observation of an official binary, never later
source code.

## Public documentation

Accessed 2026-12-17:

- https://developer.hashicorp.com/nomad/docs/job-specification/secret
- https://developer.hashicorp.com/nomad/plugins/author/secret-provider
- https://developer.hashicorp.com/nomad/docs/concepts/workload-identity
- https://developer.hashicorp.com/nomad/docs/job-specification/vault
- https://developer.hashicorp.com/nomad/docs/release-notes/v1-11-x

Documented behaviour:

- The block goes in a job, group or task. Group secrets reach every task in
  the group, and job secrets every task in the job.
- Parameters:
  - `provider`: `nomad`, `vault`, or the name of a custom plugin;
  - `path`: where the secret lives in that store;
  - `config`: provider settings, for the built-in providers only;
  - `env`: environment variables passed to a custom plugin, for custom
    providers only.
- A key is referenced as `${secret.<name>.<key>}` "as a variable within the
  task specification". The page does not list which fields accept it.
- `nomad` reads Nomad Variables with the task's workload identity. `config`
  takes `namespace`, which defaults to `default`.
- `vault` reads Vault with the token from the task's `vault` block. `config`
  takes `engine`, `kv` (the default) or `kv_v2`.
- A custom provider is an executable named after the provider in
  `client.common_plugin_dir/secrets/` on each client:
  - the operation is the first argument and `CPI_OPERATION`;
  - `fingerprint` runs at client start or reload and prints
    `{"type": "secrets", "version": "<version>"}`, a valid version;
  - `fetch <path>` gets the `env` values plus `NOMAD_JOB_ID` and
    `NOMAD_NAMESPACE`, and prints `{"result": {"<key>": "<value>"}}`, or
    `{"result": {}, "error": "<message>"}`;
  - each call must finish within 60 seconds, or the process is killed;
  - plugins run as the agent's user.
- No parameter or provider is marked Enterprise.

## Black-box evidence

- Baseline: the official Nomad 2.1.1 binary (BuildDate
  `2026-10-29T14:48:23Z`, Revision
  `d0f21042997689c7690421ede8849be694e2ce46`) in a Debian 13 container, and
  the official `hashicorp/vault:2.2.2` image,
  `sha256:dfa48c2fa2b0099ccb47681ec5c4804bf5aec9d6879ecfee07ad4b92a5427ad6`.
- Setup:
  - a disposable `-dev -acl-enabled` agent with `raw_exec`;
  - a Vault dev server with a JWT auth method at `jwt-nomad`;
  - a test secrets plugin that records each call and its environment;
  - a local HTTP server that records artifact requests;
  - all on a container network with no outside access, running synthetic jobs.
- Captured: 2026-12-17.

### Job JSON and levels

- `Secrets` exists only on tasks: `[{Name, Provider, Path, Config, Env}]`.
  There is no `Secrets` field on a job or group. One set in JSON on either is
  dropped without an error.
- Job and group blocks are copied into each task's list while the HCL is
  parsed, by the CLI and by `/v1/jobs/parse` alike. The order is the task's own
  secrets, then the group's, then the job's.
- When a task has secrets of its own and its group has secrets too, the group's
  secrets are replaced by a second copy of the task's list:

  | group | task | task's parsed `Secrets` |
  | --- | --- | --- |
  | g1 | t1 | t1, t1 |
  | g1 | t1, t2 | t1, t2, t1, t2 |
  | g1, g2 | t1 | t1, t1 |

  The server then refuses the job with `Duplicate secret "t1" found`. Job plus
  task secrets, and group secrets alone, merge correctly. A JSON job that lists
  both secrets on the task is accepted. The bug is reported upstream.

### Validation

Refused at submission:

| Case | Error |
| --- | --- |
| no `provider` | `Secret "s" is invalid: secret provider cannot be empty` |
| no `path` | `Secret "s" is invalid: secret path cannot be empty` |
| two secrets with one name | `Duplicate secret "s" found` |
| name outside `^[a-zA-Z0-9_]{1,128}$`, such as `my-secret` or `a.b` | `Secret "<name>" is invalid: secret name must match regex ^[a-zA-Z0-9_]{1,128}$` |
| `config` with a custom provider | `custom plugin provider <name> cannot use the config block` |
| `env` with `nomad` | `nomad provider cannot use the env block` |
| `env` with `vault` | `vault provider cannot use the env block` |
| `vault` provider in a task without a `vault` block | `Secret "s" has provider "vault" but no vault block` |

Accepted: an unknown provider name, an unknown `config` key for `nomad`, and
`engine = "kv_v3"` for `vault`.

### Scheduling

- The server adds a group constraint, stored in the job,
  `${attr.plugins.secrets.<provider>.version} is_set`, for every provider the
  group's tasks use, built-in providers included.
- A job using a provider that no client has stays blocked with a placement
  failure naming that constraint.
- Clients fingerprint each plugin as the node attribute
  `plugins.secrets.<name>.version`. The built-in providers appear as
  `plugins.secrets.nomad.version` and `plugins.secrets.vault.version`, both
  `1.0.0`.

### Interpolation

| Field | `${secret...}` replaced |
| --- | --- |
| task `env` | yes |
| driver `config` | yes |
| `artifact` `source` and `headers` | yes |
| task-level `service` tags | yes |
| task `meta` | no, the text stays literal |
| `template` `data` and `destination` | no |
| group-level `service` tags | no |

- A template can read a secret through an `env` variable that holds it.
- A missing key or an undefined secret stays literal in `env`. In driver
  `config`, either fails the task with `failed to parse config: Unsupported
  attribute: This object does not have an attribute named "<name>"`, as an
  unrecoverable validation failure, and the task's siblings are killed.
- Secrets do not become environment variables of their own, are not written
  under the task directory, and do not appear in the job or allocation API.
  They appear in service registrations when a task's service tags use them.

### Fetch timing

- Each task fetches each of its secrets once when it starts, before artifacts
  are downloaded and after the `vault` block's login. A job-level secret is
  fetched once per task.
- A task restart reuses the fetched values: no fetch, and no new artifact
  download.
- Nothing is watched. Five minutes after a variable changed, the task had not
  restarted or re-rendered and still had the old value, and a plugin had been
  called once.

### `nomad` provider

- `path` is the full variable path.
- A job reads its own `nomad/jobs/<job>` and `nomad/jobs/<job>/<group>/<task>`
  variables by default. Other paths need an ACL policy on the job.
- `config.namespace` reads from another namespace when a policy allows it.
- A variable that is missing or denied leaves the task pending with the event
  `Template: Missing: nomad.var.block(<path>@<namespace>.global)`. The task
  never fails. It starts when the variable appears or a policy grants access.
- A missing key stays literal.

### `vault` provider

- `engine = "kv_v2"` reads `secret/app` and `secret/data/app` alike.
- The default `kv` engine reads a version 1 mount, such as `kv1/app`.
- With the wrong engine, the task runs and references to the secret's keys
  stay literal. The default engine on a version 2 mount does give one key,
  `data` (follow-up of 2026-12-21).
- A missing path leaves the task pending with the event
  `Template: Missing: vault.read(<path>)`.

### Custom plugins

- Run as the agent's user (root here), with the working directory `/`.
- The environment holds only `CPI_OPERATION`, `NOMAD_JOB_ID`,
  `NOMAD_NAMESPACE`, `PWD` and the secret's `env` values. There is no `PATH`.
- `fingerprint` runs when the client starts.
- A fetch still running after about 60 seconds is ended with SIGTERM.

### Failures

A custom plugin's failure fails the task as unrecoverable, under the default
restart policy too:

| Plugin behaviour | Task event `Task hook failed` |
| --- | --- |
| prints an `error` | `secrets: provider "<p>" for secret "<s>" response contained error: "<message>"` |
| prints invalid JSON | `secrets: failed executing plugin "<p>" for secret "<s>": <JSON error>` |
| exits non-zero | `secrets: failed executing plugin "<p>" for secret "<s>": exit status 1` |
| runs too long | `secrets: failed executing plugin "<p>" for secret "<s>": signal: terminated` |

The plugin's standard error is not shown. The event is followed by
`Not Restarting: Error was unrecoverable`.

### Follow-up, 2026-12-19

Same binary and setup, with the client agent in its own container so that it
could be restarted, and an `exec` driver for the `volume_mount` case.

- **Job files:** 2.1.1 has no `-hcl1` flag. `nomad job run -hcl1` and
  `nomad job validate -hcl1` fail with `flag provided but not defined: -hcl1`.
- **Plugin directory:** with `common_plugin_dir` unset, the client reads
  plugins from `<data_dir>/common_plugins/secrets`, not from `plugin_dir`.
- **Fingerprinting:** plugins are fingerprinted when the client starts and on
  `SIGHUP`, never on a timer. A plugin added, or a version changed, was not
  seen in 150 seconds. After `SIGHUP`, a new plugin was listed, a changed version
  updated and a removed plugin dropped.
- **Updates:** changing a secret's `path`, `env`, `config` or `provider`, and
  adding or removing a secret, are all destructive updates. The plan diff shows
  an object `Secret` per secret, matched by name, with the fields `Name`,
  `Path`, `Provider`, `Env[<key>]` and `Config[<key>]`. Removing the last use of
  a provider removes its group constraint.
- **Interpolation:** `volume_mount` `destination` is interpolated. `user`,
  template `source` and identity `aud` are not:
  - `user` fails the task with `failed driver config validation: failed to
    identify user "${secret.<s>.<key>}"`;
  - template `source` fails it with `template: failed to read template: open
    <task dir>/${secret.<s>.<key>}`;
  - the identity token's `aud` holds the literal text.
- **Lifecycle tasks:** prestart, prestart sidecar, poststart and poststop tasks
  each fetch their own secrets when they start.
- **Client restart:** the client fetches every secret again within seconds of
  starting. The running task keeps its process and gets no event. A later task
  restart uses the values fetched at the client restart and fetches nothing.
  - A plugin that exits non-zero on that fetch fails the task: the event is
    `Task hook failed: secrets: failed executing plugin "<p>" for secret "<s>":
    exit status 1`, then `Not Restarting: Error was unrecoverable`. The
    running task is killed and the allocation fails.
  - A missing variable on that fetch leaves the running task running, with the
    event `Template: Missing: nomad.var.block(<path>@<namespace>.global)`.
    Later secrets of the task are not fetched until the variable exists again.
    The running task is then still untouched.

### Follow-up, 2026-12-20

Same binary and Vault image, with a file audit device on Vault, and a second
client with no `vault` block.

- **Fingerprint:** the client with no `vault` block also reports
  `plugins.secrets.vault.version = 1.0.0`.
- **Values that are not strings:** written with Go's default formatting, the
  same for KV v1 and v2, in `env` and in driver `config`:

  | Vault value | Interpolated text |
  | --- | --- |
  | a number or bool | as Vault returns it: `42`, `1.5`, `true` |
  | `null` | `<no value>` |
  | `{"a": "x", "n": 1}` | `map[a:x n:1]` |
  | `[1, "two"]` | `[1 two]` |

- **Nested keys:** `${secret.<s>.<key>.<field>}` stays literal in `env`. In
  driver `config` it fails the task with `failed to parse config:
  Unsupported attribute: Can't access attributes on a primitive-typed value
  (string).`
- **Denied path:** a path the task's Vault policy does not allow gives the same
  event as a missing one, `Template: Missing: vault.read(<path>)`, on KV v1
  and v2 mounts. The task stays pending.
- **Interpolation:** artifact `options`, sent as URL query parameters, and
  task-level service `canary_tags` are interpolated.
- **Keys with dots:** a Vault key `tls.crt` is used as
  `${secret.<s>.tls.crt}`, in `env` and in driver `config`. When a secret has
  both `tls` and `tls.crt`, `${secret.<s>.tls}` in driver `config` fails the
  task with `Invalid template interpolation value: Cannot include the given
  value in a string template: string required, but have object.`
- **No `secret` block:** in a task without secrets, `${secret.x.y}` stays
  literal in `env`, and in driver `config` fails the task with `Unknown
  variable: There is no variable named "secret".`
- **Nomad namespace:** without `config.namespace`, the `nomad` provider reads
  the job's own namespace. A job in the namespace `prod` read the `prod`
  variable, not the one in `default`.
- **Service meta and checks:** in a task-level `service`, `meta` stays literal
  in the registration, and an `http` check's `path` stays literal: the check
  requested `/chk-$%7Bsecret.s.pass%7D`.
- **Fetching together:** a task's `nomad` and `vault` secrets are fetched at
  the same time. Three Vault secrets were read within the same millisecond, and
  a Vault secret was read while the task's Nomad variable was missing. Only the
  missing secret is read again, after 0.25, 0.5, 1, 2, 4, 8 and 16 seconds, and
  only it gets a `Missing` event.
- **Client restart with the `vault` provider:** as with the other providers,
  each secret is read again within seconds, the running task keeps its process
  and gets no event, and a later task restart uses the new values. A secret
  deleted while the client was down leaves the running task running with the
  event `Template: Missing: vault.read(<path>)`. The read completes once the
  secret exists again.
- **Task restart while that read waits:** the restart is held until the read
  completes. The task then restarts with the new values.

### Follow-up, 2026-12-21

Nomad 2.1.1 and Wander side by side, against Vault 2.2.2 in dev mode with
Vault's `nomad` secrets engine as a dynamic engine: leases of 60 seconds,
renewable up to 600, issuing tokens on a third Nomad server with ACLs on. Both
behaved the same.

- **Dynamic secrets:** the secret is read once, when the task starts, and its
  lease is never renewed. At 60 seconds the lease ended, Vault deleted the
  token it had issued, and the task kept running with it.
- **Client restart:** each restart reads the secret again, which creates a new
  lease and a new token that the running task never gets.
- **Job stop:** no lease is revoked, and neither is the task's Vault token, so
  the credentials last until their lease ends.
- **Wrong engine on KV v2:** with the default `kv` engine on a version 2
  mount, `${secret.<s>.data}` is the whole secret, `map[pass:vpass
  user:vuser]`, and `${secret.<s>.user}` stays literal. `secret/app` and
  `secret/data/app` behave the same.
- **Vault's default policy** allows `sys/leases/renew` and
  `sys/leases/lookup`, but not `sys/leases/revoke`.

### Follow-up, 2026-12-21, plugins

Same binary, with the server and client agents in one container and
`common_plugin_dir` set. One test plugin, copied under many names, logged each
call with its arguments, environment, working directory and user.

- **Fingerprint calls:** each plugin is run once, one after another, with
  `fingerprint` as the only argument, `CPI_OPERATION=fingerprint` as the only
  variable, the working directory `/` and the agent's user. The client
  registers only after every plugin has answered: with a plugin that never
  answered, it registered after 64 seconds.
- **Fingerprint output:**

  | Plugin prints | Result |
  | --- | --- |
  | `{"type": "secrets", "version": "1.2.3"}` | listed as `1.2.3` |
  | an extra field | listed |
  | version `v1.0.0` or `1.0.0-beta.1+meta` | listed, with the version as printed |
  | no `type`, another `type`, or version `null` | not listed, nothing logged |
  | version `abc` | not listed; `secrets plugin failed fingerprint: plugin=<p> error="malformed version: abc"` |
  | version `1` (a number) | not listed; error `json: cannot unmarshal number into Go struct field .version of type version.Version: JSON value must be string type` |
  | a second object after the first | not listed; error `invalid character '{' after top-level value` |
  | nothing | not listed; error `unexpected end of JSON input` |
  | valid output, exit 1 | not listed; error `exit status 1` |
  | nothing for over a minute | not listed after about 62 seconds; error `signal: terminated` |

- **Plugin files:** a symlink, a name with an upper-case letter, a name with a
  dot, a name starting with a dot and a file anyone can write are all run and
  listed. A file without the execute bit and a file in a subdirectory are never
  run. A plugin named `nomad` or `vault` is run and logged as detected, but the
  attribute stays `1.0.0` and the job's secrets use the built-in provider.
- **Fetch environment:** `env` values are interpolated with the task's
  environment: `${NOMAD_JOB_ID}`, `${NOMAD_ALLOC_ID}`, `${NOMAD_TASK_NAME}`,
  `${node.unique.name}`, `${meta.<key>}` and `${attr.<key>}` all resolved, and
  `${NOMAD_SECRETS_DIR}` gave the directory's path on the host. A
  `${secret.<s>.<key>}` reference resolves to a built-in provider's secret or
  a plugin secret listed earlier in the task; a plugin secret listed later
  stays literal, and so does `${env.<task env var>}`.
- **Fetch output:**

  | Plugin prints | Result |
  | --- | --- |
  | string values | used |
  | a `null` value | an empty string, in `env` and driver `config` |
  | a number, bool, object or list value | task fails: `failed executing plugin "<p>" for secret "<s>": json: cannot unmarshal <number, bool, object or array> into Go struct field .result.<key> of type string` |
  | `"result": "x"` | task fails: `... json: cannot unmarshal string into Go struct field .result of type map[string]string` |
  | `{}` or `"result": null` | the task runs; references stay literal |
  | `"error": ""` | task fails: `provider "<p>" for secret "<s>" response contained error: ""` |
  | `"error": null` | no error |
  | `"error": 5` | task fails: `... json: cannot unmarshal number into Go struct field .error of type string` |
  | `result` and a non-empty `error` | task fails with the error |
  | a second object after the first | task fails: `... invalid character '{' after top-level value` |
  | 2 MiB of output | accepted |

- **Keys with dots:** nest as for the built-in providers. With both `tls` and
  `tls.crt`, both resolve in `env`; `${secret.<s>.tls}` in driver `config`
  fails with `string required, but have object`.
- **Error text:** the plugin's `error` is shown as printed. An `env` value it
  contains is not redacted.
- **Standard error:** a plugin that exits 0 after writing to standard error,
  100 bytes or 2 MiB, crashed the client with a nil pointer panic in the
  secrets plugin fetch.
- **Order:** the built-in providers' secrets are fetched first. Plugin
  secrets are fetched only after all of them have arrived, one at a time, in
  the task's order: the first plugin secret, listed before a missing
  variable, was fetched only once the variable existed. Two secrets with the
  same plugin and path ran the plugin twice.
- **Removed plugin:** a job placed while a plugin was listed, run after the
  file was deleted, failed with `secrets: 1 error occurred: * plugin not
  found: "<p>"`.

### Not observed

- Connect sidecar tasks.
- OpenBao.
