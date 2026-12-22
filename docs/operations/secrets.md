# Secret Block Operator Guide

This guide covers the job `secret` block and its two built-in providers:
`nomad`, which reads Nomad Variables, and `vault`, which reads Vault or
OpenBao secrets, KV or dynamic. It covers writing the job, where a secret can be
used, what the client does, dynamic secrets, troubleshooting, and the
differences from Nomad.

A task fetches its secrets when it starts and uses them through
`${secret.<name>.<key>}` in its settings, so a secret never has to be rendered
into a file first. The client keeps the fetched values in memory. A value used
in the task's `env` or driver `config` is saved in the client's state database
with the rest of the task's settings, as any other environment value is.

The evidence for each rule below, and the places where Wander deliberately
differs from Nomad, are in the [secret block plan](../plans/secret-block.md).
[The compatibility matrix](../compatibility/secret-block.json) maps each
behaviour to its evidence and tests.

## Read this first

1. **Upgrade every server to 0.3.0 before submitting a job with secrets.** Until
   then such jobs are refused with HTTP 503, since an older server would drop
   the secrets from its copy of the job.
2. **Upgrade the clients too.** Clients from 0.3.0 report both built-in
   providers. A job with secrets is placed only on clients that report every
   provider its tasks use, so until a client is upgraded it gets none of them.
3. **Artifacts now download after the Vault login.** In a task with both an
   `artifact` and a `vault` block, artifacts used to download first. They now
   download after the login and after the task's secrets are fetched, so an
   artifact can use a secret.
4. **Custom providers are not supported yet.** A job using a provider other
   than `nomad` or `vault` is accepted but stays blocked, since no client
   reports the provider.

## Write the job

```hcl
job "app" {
  group "web" {
    task "server" {
      driver = "docker"

      vault {}

      secret "db" {
        provider = "vault"
        path     = "secret/app/db"
        config {
          engine = "kv_v2"
        }
      }

      secret "flags" {
        provider = "nomad"
        path     = "nomad/jobs/app"
      }

      env {
        DB_USER = "${secret.db.user}"
      }

      config {
        image = "example/app:1.4"
        args  = ["--password", "${secret.db.password}", "--mode", "${secret.flags.mode}"]
      }
    }
  }
}
```

- `secret` blocks go in a job, a group or a task. Job and group secrets are
  copied into every task below them, after the task's own: task, then group,
  then job.
- The name is 1 to 128 letters, digits and underscores, and is unique in the
  task.
- `provider` and `path` are required. `config` takes the built-in provider's
  settings below; `env` is for custom providers only.
- Any change to a task's secrets replaces its allocations.

### The `nomad` provider

- `path` is the full variable path, such as `nomad/jobs/app`.
- `config { namespace = "<ns>" }` reads another namespace. Without it the
  provider reads the job's own namespace.
- The read uses the task's workload identity. A task can read its own job's
  variables under `nomad/jobs/<job>`, `nomad/jobs/<job>/<group>` and
  `nomad/jobs/<job>/<group>/<task>` without a policy. Any other path needs an
  ACL policy attached to the job.

### The `vault` provider

- The task needs a `vault` block. The secret is read with the task's Vault
  token, after the block's login, so the token's policies must allow the path.
- `config { engine = "kv_v2" }` reads a KV version 2 mount. `path` can be given
  as `<mount>/<path>` or `<mount>/data/<path>`. The default engine, `kv`, reads
  a version 1 mount.
- With the wrong engine the read still succeeds, so the task runs. The default
  engine on a version 2 mount gives one key, `data`, which holds the whole
  secret as `map[<key>:<value> ...]`, and references to the secret's own keys
  stay literal. `kv_v2` on a version 1 mount gives no keys.

## Use a secret

`${secret.<name>.<key>}` is replaced in:

| Field | Replaced |
| --- | --- |
| task `env` | yes |
| driver `config` | yes |
| `artifact` `source`, `options` and `headers` | yes |
| task-level `service` `tags` and `canary_tags` | yes |
| `volume_mount` `destination` | yes |
| task `meta` | no |
| `service` `meta` and checks | no |
| `template` `data`, `source` and `destination` | no |
| `user` and identity `aud` | no |
| group-level `service` tags | no |

- A key with dots nests: a key `tls.crt` is `${secret.<name>.tls.crt}`.
- A value that is not a string uses Go's default formatting: `42`, `true`,
  `map[a:x n:1]`, `[1 two]`. A `null` value is `<no value>`.
- A secret is not an environment variable of its own. A template can read one
  through an `env` variable that holds it.
- Values in service tags reach the service catalogue, where anyone who can
  read the catalogue sees them. When a service's tags change, as on a canary
  promotion, the client also logs the old and new tags at `TRACE` level.

## What the client does

- **When.** A task fetches its secrets when it first starts, after the `vault`
  block's login and before volume mounts and artifacts. A job or group secret
  is fetched once per task. Lifecycle tasks fetch their own.
- **Together.** All of a task's secrets are fetched at the same time, and
  secrets with the same path and namespace share one read.
- **Waiting.** A missing or denied secret leaves the task pending. The client
  reads it again with the agent's `template` retry settings, `nomad_retry` and
  `vault_retry`: by default after 0.25 seconds, doubling up to a minute, with
  no limit. When `attempts` is set and runs out, the task fails. After three
  seconds of waiting, the task gets an event naming the secrets still missing,
  and a new one each time one of them is fetched while others still wait. When
  the task's Vault token or workload identity is renewed during the wait, the
  fetch starts again with the new one.
- **Task restarts** reuse the values fetched at the start, except a dynamic
  secret whose lease has ended, which is fetched again. Nothing is watched or
  fetched again while the task runs.
- **Client restarts** fetch every secret again, since the client does not keep
  the fetched values. The running task keeps its process and the values it
  started with, and its next restart uses the new ones. If a secret cannot be
  read, the task keeps running: the client waits as above, and when `attempts`
  runs out the task gets an event with the error and the client tries again,
  after 5 seconds at first and up to 3 minutes apart.
- **Redaction.** An artifact download error, in task events and in the client
  log, has the task's secret values replaced with `[redacted]`, including their
  URL-encoded forms. A source URL that fails to parse and holds a secret is
  reported without the parser's detail. The `exec`, `raw_exec` and `java`
  drivers log the command they start without its arguments.

## Dynamic secrets

A Vault read that comes with a lease, such as database or cloud credentials
from a dynamic secrets engine, is a dynamic secret. KV reads have no lease.

- **Renewal.** While the task runs, the client renews the lease with the task's
  Vault token for as long as Vault allows. Vault's default policy allows it.
- **Lease end.** When a lease can no longer be renewed, usually at the role's
  maximum TTL, the task gets an event naming the secret. The running task keeps
  the credentials, which stop working when the lease ends, and its next restart
  fetches new ones.
- **Revocation.** When the task stops for good, the client revokes its leases,
  so the credentials stop working at once. Revoking needs this in the task's
  Vault policy, which Vault's default policy does not have:

  ```hcl
  path "sys/leases/revoke" {
    capabilities = ["update"]
  }
  ```

  Without it the client logs a warning and the credentials last until their
  lease ends.
- **Client restarts** read new credentials, with a new lease. The running task
  keeps its old credentials, whose lease the client renews until the task exits
  and then revokes. A task that was not running starts with the new
  credentials, and the old lease is revoked at once.
- **Client shutdown.** A client that shuts down while the task runs stops
  renewing without revoking, so a lease can end while the client is down.

## Troubleshooting

| Symptom | Cause |
| --- | --- |
| Event `Template: Missing: nomad.var.block(<path>@<ns>.global)` | The variable does not exist, or the job's policies do not allow reading it |
| Event `Template: Missing: vault.read(<path>)` | The secret does not exist, or the task's Vault policies do not allow reading it |
| `${secret...}` stays literal in `env` | Wrong key or secret name, a nested reference, or the wrong `engine` |
| `failed to parse config: Unsupported attribute: This object does not have an attribute named "<name>"` | Driver `config` uses an undefined secret or key |
| `Unknown variable: There is no variable named "secret".` | Driver `config` uses a secret in a task with no `secret` block |
| `Invalid template interpolation value: ... string required, but have object.` | Driver `config` uses `tls` when the secret also has keys such as `tls.crt` |
| The job stays pending with a constraint on `${attr.plugins.secrets.<provider>.version}` | No client reports the provider: an older client, or a custom provider |
| Event `secrets: the Vault lease of secret "<name>" can no longer be renewed, so the next task start fetches it again` | The lease reached its maximum TTL, or the task's Vault token can no longer renew it |
| Client log `failed to revoke Vault lease, it ends at its TTL` | The task's Vault policies do not allow `sys/leases/revoke` |

## Differences from Nomad

- A task with secrets of its own keeps its group's secrets. Nomad 2.1.1
  replaces them with a second copy of the task's, then refuses the job as a
  duplicate.
- Artifact download errors are redacted. Nomad documents no redaction.
- Dynamic secrets are renewed while the task runs and revoked when it stops.
  Nomad 2.1.1 reads them once, so the credentials stop working at the end of
  their first lease, and revokes nothing when the task stops.
- Custom provider plugins are not supported yet.
