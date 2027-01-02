# Wander Operator Runbook

This runbook covers installation, configuration, migration, upgrade, rollback,
backup, restore, known limitations, and first-line troubleshooting for the
Wander 0.2.x and 0.1.x release lines.

## Supported starting points

- A new Wander cluster may be installed from a Wander release archive.
- An existing open-source HashiCorp Nomad 1.6.5 cluster may be migrated by
  replacing binaries in a rolling operation.
- An existing Wander 0.1.x cluster may be upgraded to 0.2.0 in a rolling
  operation. See [Upgrade from 0.1.x to 0.2.0](#upgrade-from-01x-to-020).
- Newer Nomad versions, Nomad Enterprise-only features, and downgrades from
  later state formats are not supported sources for this in-place migration.
  A cluster on a newer Nomad release is moved with `wander operator migrate`;
  see [Migrate a cluster to Wander](migrate-a-cluster.md).
- Preview releases are for compatibility and UI testing. Use a stable release
  for production.

Always take a verified snapshot and retain the previous binary before changing
a cluster.

## Install a release archive

Release assets are published at
<https://github.com/open-wander/wander/releases>. Select the archive matching
the target operating system and architecture:

```text
wander_VERSION_linux_amd64.zip
wander_VERSION_linux_arm.zip
wander_VERSION_linux_arm64.zip
wander_VERSION_darwin_amd64.zip
wander_VERSION_darwin_arm64.zip
wander_VERSION_windows_amd64.zip
```

The Linux arm (32-bit) archive is built for each release, and the release
workflow checks that it starts under emulation. It is not tested on 32-bit
hardware. Report problems on that platform as GitHub issues.

Download the archive and `wander_VERSION_SHA256SUMS` from the same release.
Verify the archive before extracting it. On Linux:

```shell
grep "wander_VERSION_OS_ARCH.zip" wander_VERSION_SHA256SUMS | sha256sum -c -
```

On macOS:

```shell
grep "wander_VERSION_OS_ARCH.zip" wander_VERSION_SHA256SUMS | shasum -a 256 -c -
```

Extract the archive, place `wander` (or `wander.exe`) on the service account's
`PATH`, and verify it:

```shell
wander version
wander -help
```

Release archives contain one executable with the web UI embedded. No Node.js
runtime or separate web server is required.

## Configure and start Wander

Wander retains the Nomad 1.6.5 HCL configuration, job-file, API, plugin, and
state contracts. Existing `.nomad` job files and inherited `NOMAD_*`
environment variables remain compatibility inputs. Prefer `WANDER_*` aliases
where Wander provides them for new automation.

For a local, non-production smoke test:

```shell
wander agent -dev
```

The API listens on the configured HTTP address. The embedded UI is available
at `/ui/`, and `/` redirects there. It is enabled by default and can be disabled
without disabling the API:

```hcl
ui {
  enabled = false
}
```

Production agents should continue to use explicit server/client configuration,
persistent `data_dir` storage, TLS, ACLs, and the same service supervision used
for the 1.6.5 deployment. Change the service executable from `nomad` to
`wander`; do not rename or recreate the existing data directory during a
rolling migration.

### What the default configuration exposes

The Linux packages install `/etc/wander.d/wander.hcl`, which runs one node as
both server and client with `bind_addr = "0.0.0.0"`, and the packaged systemd
unit runs the agent as root. ACLs and TLS are off. An agent with no
`bind_addr` set also listens on every network interface.

In that state anyone who can reach the HTTP port (4646) can do anything the API
offers, including running jobs on the node and reading and writing variables.
The web UI is served on the same port.

To restrict it, before the node is reachable by others:

- Listen on one address only. `bind_addr = "127.0.0.1"` keeps a single-node
  install on the loopback interface. A cluster needs an address that its other
  members can reach.
- Restrict ports 4646, 4647 and 4648 with a firewall.
- Enable ACLs with `acl { enabled = true }` and create the first management
  token with `wander acl bootstrap`.
- Enable TLS and set a gossip encryption key, as described in
  [Protect the server ports](#protect-the-server-ports).

A `-dev` agent listens on the loopback interface, with ACLs and TLS off. A
`-dev-connect` agent listens on every interface. An agent in either mode that
listens beyond the loopback interface without ACLs logs a warning at start.

### Joining the cluster

Joining needs no ACL token, with ACLs on or off. A client registers with the
servers without one, and `/v1/agent/join` asks a server agent to join an address
without one. What keeps other hosts out of the cluster is the gossip encryption
key, for servers joining by gossip, and TLS with `verify_server_hostname`, for
the RPC port. Set both, and restrict who can reach the agent ports. See
[Protect the server ports](#protect-the-server-ports).

### How settings from several sources combine

The agent merges its defaults, the `-dev` preset, each configuration file in
order and the command line. For most values a later source replaces an earlier
one. Most on/off settings, such as `enable_debug`, `tls.rpc`,
`tls.rpc_upgrade_mode` and `telemetry.require_token_for_metrics`, combine as
"on if any source turns it on": `false` in a later file does not turn off a
`true` from an earlier one. To turn such a setting off, remove the `true` from
every source that sets it, then restart the agent. Lists differ by setting:
`http_api_cors_allowed_origins` and `http_allowed_hosts` collect the entries of
every source.

### Optional restrictions

These settings are off unless set.

```hcl
telemetry {
  require_token_for_metrics = true
}

http_api_cors_allowed_origins = [
  "https://dashboard.example.com",
]
```

- `telemetry.require_token_for_metrics` makes `/v1/metrics` require a token with
  `agent:read` when ACLs are enabled. Give scrapers such a token first.
- `http_api_cors_allowed_origins` lists the browser origins, besides the agent's
  own, that may read the routes that send CORS headers and may change state
  through the API. Without it every origin may read those routes. See
  [Cross-site writes through the HTTP API](#cross-site-writes-through-the-http-api).

Servers refuse two older RPC connection modes on the server RPC port, plain RPC
and the first multiplexing mode. Wander agents do not open connections in
either mode. A tool that speaks one of them is refused, and the server logs a
warning, until the server sets:

```hcl
limits {
  rpc_legacy_modes = true
}
```

The setting is read when the agent starts. An older agent ignores it.

Add these keys only to an agent that runs this release, and remove them before a
rollback: an older agent refuses to start when its configuration contains
`telemetry { require_token_for_metrics }` or
`client { host_volume_register_allowed_paths }`. The second is described in
[Dynamic host volumes](dynamic-host-volumes.md).

### The web UI and other services on the same host name

The web UI keeps the ACL token in a browser cookie. Browsers do not separate
cookies by port, so they send it to any service on the same host name. Serve the
UI from a host name that no workload or other service shares, for example
through a reverse proxy with its own name, rather than from the address of a
client node that runs workloads.

### Protect the server ports

ACLs authenticate callers of the API. They do not authenticate servers to each
other. Servers verify one another only when `tls.rpc` and
`tls.verify_server_hostname` are `true` and `tls.rpc_upgrade_mode` is off.
With TLS off or in upgrade mode, a host that reaches the server RPC port is
treated as a server without an ACL token. With TLS enforced but
`verify_server_hostname` off, the port requires a certificate from the cluster
CA, but any such certificate counts as a server's, including a client's.

A gossip encryption key stops a host from joining by gossip. It is not checked
on the RPC port, so it does not replace TLS.

A server configuration with both protections, for a new cluster:

```hcl
server {
  enabled = true
  encrypt = "<gossip key>"
}

tls {
  rpc                    = true
  verify_server_hostname = true

  ca_file   = "/path/to/ca.pem"
  cert_file = "/path/to/server.pem"
  key_file  = "/path/to/server-key.pem"
}
```

Do not apply it directly to a running cluster that uses plaintext RPC. A server
with `rpc = true` and upgrade mode off closes every connection without TLS.
Follow [Enable RPC TLS on a running cluster](#enable-rpc-tls-on-a-running-cluster)
and [Introduce a gossip key](#introduce-a-gossip-key).

#### Garbage collection runs on the leader

Garbage collection, including the rekeying of variables, runs on the leader and
uses the leader's garbage collection thresholds. This also holds for a leader
with `num_schedulers = 0`. The leader does not hand this work, or the token it
runs with, to a caller of the scheduling RPCs. Earlier releases did. The
exposure is closed once every server is upgraded, because an older server that
becomes leader still sends both.

#### Allowed Host names

A web page on an attacker's domain can make that domain resolve to the agent's
address. The browser then treats the agent as the page's own origin, so the
page can read and write whatever a caller without a token may: everything with
ACLs disabled, including on a `-dev` agent, and otherwise what the anonymous
policy allows. `http_allowed_hosts` lists the names that the agent serves on its
TCP HTTP listener:

```hcl
http_allowed_hosts = [
  "wander.example.com",
  "wander.service.consul",
]
```

Each entry is a host name or an IP address only, with no scheme, port or path.
Write a non-ASCII name in its punycode (`xn--`) form. Listing an IP address adds
nothing, because every `Host` that is an IP literal is already served, but it
does switch the check on.

With a list set, a request is served only if its `Host`, ignoring the port,
letter case and one trailing dot, is an IP address, `localhost`, a host name in
the agent's `advertise.http` or HTTP bind address, or a listed name, and a
request with an empty `Host` is also served. The agent answers any other request
with `421` and logs a warning for the first refusals and then at most one per
second, with further ones at debug level. The one exception is `OPTIONS *`,
which the HTTP server answers itself before any handler and which reveals
nothing.

The check is off unless the option is set, and `[]` also leaves it off. To
enforce only the names that the agent already knows, list `localhost`. There are
no wildcards. A change needs a restart, because a reload does not apply it,
although a reload fails on an invalid value. Add the option only after every
agent that reads the file runs 0.3.0, and remove it before a rollback, because
0.2.x refuses to start with a configuration key that it does not know.

List every name by which something reaches the agent:

- DNS names that the CLI, Terraform-style tools, autoscalers and CI use, such as
  a Consul service name or a load balancer name.
- Names that Vault, OpenBao, Consul or other verifiers use to fetch
  `/.well-known/jwks.json` and the discovery document. If these are refused,
  workload logins fail later, and the error appears away from the agent.
- Names by which Prometheus reaches its targets.
- A custom `Host` that a load balancer health check sends.
- Behind a reverse proxy, the public name if the proxy forwards the original
  `Host`, or the upstream name if the proxy rewrites it. This also applies if
  `advertise.http` points at a proxy that rewrites `Host`: list the rewritten
  name, which the web UI's own requests then carry.

Enable it on one agent at a time and watch that agent's log for
`refused request for unknown host`, which names the `Host` that was sent.

The option is not authentication. A client that is not a browser can send any
`Host`. Routes that grant cross-origin reads to every origin are protected by
ACLs, not by this option. The task API socket inside an allocation is not
checked.

#### Certificate names

With `verify_server_hostname` on:

- Each server certificate needs `server.<region>.nomad` as a DNS SAN. The
  common name is not enough, because the connecting side ignores it.
- Each client certificate needs `client.<region>.nomad` for its own region, as a
  DNS SAN or the common name.
- A client certificate must not carry any `server.<region>.nomad` name.

A server with the option on refuses the TLS connection of a client whose
certificate is named otherwise, and logs `invalid role or region for
certificate`. Check every certificate before turning the option on.

#### Ports

Restrict the RPC and serf ports with a firewall to the hosts of the cluster.
Servers need both ports, including servers of other federated regions. Clients
need the RPC port but not the serf port.

#### Start-up warnings

A server with ACLs enabled that lacks TLS enforcement logs this warning when it
starts, if `tls.rpc` is off or upgrade mode is on:

```text
ACLs are enabled but servers are not verified by certificate: a host that reaches the server RPC port is treated as a server without an ACL token; set tls.rpc and tls.verify_server_hostname to true, and turn tls.rpc_upgrade_mode off
```

If TLS is enforced and only `verify_server_hostname` is off, it logs this one
instead:

```text
ACLs are enabled but server certificates are not checked by name: any host with a certificate from the cluster CA, including a client, is treated as a server without an ACL token; set tls.verify_server_hostname to true
```

If it also has no gossip key, either warning is followed by:

```text
no gossip encryption key is set either, so a host that also reaches the serf port can join as a server
```

The agent checks these settings only when it starts. A reload logs no new
warning.

With ACLs enabled, `wander operator root keyring list` needs a management token.

#### Enable RPC TLS on a running cluster

This order follows from how the server and client code accept and open
connections. Rehearse it on a test cluster first. "Every server" includes the
servers of all federated regions.

Between steps, check that the cluster has a leader, that every server peer is
healthy and that clients are still heartbeating (`wander node status` shows them
`ready`).

1. Put the CA and a certificate with the names above on every server and client.
   Do not set `verify_server_hostname` yet.
2. On each server, set `tls.rpc = true` and `tls.rpc_upgrade_mode = true` with
   the certificate files, then send `SIGHUP`. Do one server at a time, the
   followers first and the leader last. A server in this state accepts both TLS
   and plaintext, but opens only TLS connections.
3. On each client, add a `tls` block with `rpc = true` and the certificate
   files, then send `SIGHUP`. Start only after every server has finished step 2,
   because a server without TLS refuses a TLS connection.
4. Turn upgrade mode off on the servers with
   [Turn RPC upgrade mode off](#turn-rpc-upgrade-mode-off).
5. When every certificate carries the right name, set
   `verify_server_hostname = true` on each server and restart it, one server at
   a time. Set it on clients too if they should check the server's name.

Step 2 is not free of errors. Until the leader has TLS, a server that already
has it cannot forward requests to the leader, so requests and client heartbeats
sent to that server fail. It also could not reach the plaintext servers if it
became leader. Finish all servers without a pause: a client that misses its
heartbeats for long enough is marked down.

#### Introduce a gossip key

Introducing a key on a running cluster means stopping all servers and then
starting them all with the key. The control plane is unavailable for that time.
All federated regions share one gossip pool, so include the servers of every
region.

Do not do it one server at a time. Servers with and without the key see each
other as failed, and dead server cleanup may then remove live servers from Raft.

The agent ignores `encrypt` when `server/serf.keyring` already exists in the
data directory, and uses the keys in that file. Check for it on each server
before you start.

### Unknown job fields

A job file can contain blocks or attributes that Wander does not know, for
example a job file written for a later Nomad release. Wander registers and
plans such a job without those fields and returns one warning for each, naming
its path:

```text
Job Warnings:
2 warnings:

* group "web" -> task "app": unknown field "foo"
* job: unknown field "bar"
```

This covers job files given to `wander job run` and `wander job plan`, which
print the warnings to stderr and exit as they would without them, and JSON
jobs sent to `/v1/jobs`, `/v1/job/<id>` and `/v1/job/<id>/plan`. JSON paths use
the JSON key names, for example `group "web" -> task "app" -> Resources`.
`wander job validate` prints the same warnings.

To refuse such jobs instead, set `reject_unknown_job_fields` at the top level
of the agent configuration:

```hcl
reject_unknown_job_fields = true
```

An agent with this option answers those requests with HTTP 400 and lists the
same paths. The option applies to the agent that receives the HTTP request, so
set it on every agent that serves the API. It defaults to `false`.

## Change TLS settings on a running agent

Send `SIGHUP` to the agent process to reload its configuration.

A reload applies these changes to the `tls` block:

- The certificate files (`ca_file`, `cert_file` and `key_file`), including a
  change to their contents.
- `http` and `rpc`.
- `rpc_upgrade_mode`, on servers.

These options need a restart of the agent:

- `verify_server_hostname`
- `verify_https_client`
- `tls_min_version`
- `tls_cipher_suites`

The agent logs a warning for each of these that has been changed but is not in
effect, and repeats it on every reload until the agent is restarted.

A reload that rebuilds a listener for another reason also applies the pending
changes to restart-only options that the listener uses:

- A change to the certificate files, `rpc` or, on servers, `rpc_upgrade_mode`
  rebuilds RPC, which applies `verify_server_hostname`, `tls_min_version` and
  `tls_cipher_suites`.
- A change to the certificate files or `http` rebuilds the HTTP listener, which
  applies `verify_https_client`, `tls_min_version` and `tls_cipher_suites`.

Resolve pending edits to restart-only options, by restarting the agent or
reverting them, before a certificate rotation and before turning upgrade mode
off. For example, a pending `verify_https_client = true` becomes active at the
next certificate reload, and the HTTP listener then refuses API and UI users who
have no client certificate.

A later configuration file cannot override `true` with `false`. To turn upgrade
mode off, remove or change `rpc_upgrade_mode = true` in the file where it is
set.

When the RPC settings of a server are reloaded, its RPC port closes and reopens.
RPC connections are re-established. An interrupted `exec` session has to be
started again. An existing inbound session can stay open until its next stream
arrives.

### Turn RPC upgrade mode off

1. Confirm that `tls.rpc` is `true` on every server and client, and that every
   server certificate carries the name `server.<region>.nomad`.
2. Set `rpc_upgrade_mode` to `false` and send `SIGHUP`, one server at a time.
   Change the followers first and the leader last. Between steps, wait until the
   cluster has a leader and every peer is healthy.
3. Watch the server logs for both kinds of refusal: `non-TLS connection
   attempted with RequireTLS set`, and `refused raft connection`, which means
   that a peer's certificate does not carry `server.<region>.nomad`. Check that
   every Raft peer is healthy before moving to the next server.
4. To roll back, set `rpc_upgrade_mode` to `true` again and send `SIGHUP`.

## Migrate from Nomad 1.6.5

The tested migration is a rolling binary replacement that preserves the
existing state and configuration.

1. Confirm every server and client reports open-source Nomad 1.6.5.
2. Confirm the cluster has a healthy leader and quorum, and that expected
   clients and workloads are healthy.
3. Save a snapshot and copy it off the cluster:

   ```shell
   nomad operator snapshot save pre-wander.snap
   ```

4. Retain the exact Nomad 1.6.5 executable and service definition for rollback.
5. Replace one server executable with Wander, restart that server, and wait for
   it to rejoin before continuing. Never restart multiple voting servers at the
   same time.
6. After each server replacement, verify leader/quorum health, variables, jobs,
   allocations, and ACL access.
7. When all servers run Wander, replace clients in controlled batches. Drain a
   client first when workload policy requires rescheduling rather than an
   in-place client restart.
8. Verify the UI, logs, exec, job mutations, namespaces, regions, services, and
   a representative workload before declaring the migration complete.

Do not run Nomad and Wander concurrently against the same local data directory.

### Agent shutdown limit

After a shutdown signal the agent stops the client, then the server, then the
remaining components. If that does not finish within `shutdown_timeout`, the
agent logs an error (`agent shutdown did not finish within limit; writing
goroutine dump to stderr`, with the limit), writes a dump of every goroutine to
stderr and exits with a non-zero status. Under systemd the dump is in the
journal (`journalctl -u wander`); with `log_file` set the dump still goes to
stderr, not to the log file. A second signal during shutdown is ignored, as
before.

```hcl
shutdown_timeout = "60s"
```

- The default is `60s`. The value is a duration and must be greater than zero.
- The packaged unit sets no `TimeoutStopSec`, so systemd uses its default of
  90 seconds and then sends SIGKILL. Keep `shutdown_timeout` below that, or
  raise `TimeoutStopSec` to match with a drop-in
  (`systemctl edit wander`); otherwise systemd kills the agent before the dump
  is written.
- The limit covers `Agent.Shutdown`, not the graceful leave on
  `leave_on_interrupt` or `leave_on_terminate`, which stays bounded at five
  seconds, and not `drain_on_shutdown`.
- In `-dev` mode the client destroys all allocations on shutdown, so slow
  container stops can hit the limit and produce a non-zero exit.

## Upgrade Wander

Use the same rolling procedure for every Wander upgrade:

1. Read the changelog and known limitations.
2. Verify the archive checksum and retain the installed binary.
3. Save and verify a fresh snapshot.
4. Upgrade servers one at a time, waiting for membership and quorum health.
   `wander server members` shows the Wander release of each server in its
   `Wander Version` column.
5. Upgrade clients in controlled batches. `wander node status -verbose` shows
   the Wander release of each client.
6. Exercise representative API, UI, scheduling, log, and exec operations.

Do not skip directly across a release whose notes require an intermediate step.

Upgrading from 0.1.1 to 0.1.2 adds dynamic host volumes. Upgrade the binary
before adding the new client configuration keys, and expect volume writes to
be refused until every server runs 0.1.2. The
[dynamic host volumes guide](dynamic-host-volumes.md#upgrade-from-011) gives
the order.

Upgrading to 0.4.0 adds external admission controllers. Nothing changes on a
server that configures none, apart from two job endpoint changes that apply
either way; the
[admission controllers guide](admission-controllers.md#upgrade-and-downgrade)
describes both, and its [recovery runbook](admission-controllers.md#recovery)
should be read before the first controller is configured.

## Upgrade from 0.1.x to 0.2.0

Wander 0.2.0 upgrades in place from any 0.1.x release with the rolling
procedure above. It keeps the configuration and data directory. Read the
[0.2.0 changelog](../../CHANGELOG.md#020-december-13-2026) first. Upgrading
from 0.1.1 or earlier also adds dynamic host volumes, so the
[0.1.1 to 0.1.2 order](dynamic-host-volumes.md#upgrade-from-011) applies as
well.

### Before you start

1. Check `num_schedulers` in every server configuration. Wander 0.2.0 accepts
   values from 0 to 1024 and refuses to start with a larger value. The same
   limit applies to the scheduler worker API and to a configuration reload.
2. Check the ACL tokens that plan or validate jobs, for example in CI. Job plan
   and job validate now check the host volume and CSI volume mount capabilities
   that job register checks. A token that may submit or read jobs but not mount
   a volume the job requests now gets `Permission denied`.
3. Check `https_handshake_timeout` in the agent configuration. The HTTP API
   now closes a connection that has not sent its request headers within 30
   seconds, and with TLS a handshake is limited to 30 seconds. A larger
   `https_handshake_timeout` no longer extends it.
4. Remove `tls_prefer_server_cipher_suites` if the configuration sets it. It
   has no effect, and the agent logs a warning at start.
5. Check tools that write to the web UI. The UI refuses POST, PUT and DELETE
   requests that a browser marks as cross-site, or that carry an `Origin`
   naming another host without the htmx request header. Wander 0.2.x does not
   apply this rule to the HTTP API. Wander 0.3.0 does apply a
   [cross-site rule to the HTTP API](#upgrade-from-02x-to-030).
6. Check tools that read task files. The file system endpoints, which
   `wander alloc fs` and the UI file browser use, now refuse files in a task's
   `secrets/` and `private/` directories reached through a symlink, and refuse
   listing, statting and watching those directories.

### Upgrade order

1. Save and verify a snapshot, and retain the 0.1.x binary.
2. Upgrade the servers one at a time.
3. Upgrade the clients in batches.

Until every server in the region runs 0.2.0:

- Jobs with a named workload identity, including jobs that get
  `vault_default` from the agent's `default_identity`, are refused.
- A host volume that the client reports as unavailable at create or register
  is still stored as `ready`.

A task that a client started before its upgrade keeps its old executor until
the task restarts. `alloc exec` into such a task after the client upgrade can
fail with "plugin is shut down" and end the task, as it could after any client
restart on 0.1.x. Drain the client for the upgrade, or restart those tasks,
before relying on `alloc exec`.

### After the upgrade

Wander 0.2.0 adds Vault and OpenBao login with workload identities. The token
workflow, in which servers derive task tokens with their own Vault token, is
deprecated and keeps working alongside the login. Move jobs one at a time with
the [workload identity guide](workload-identity.md#move-from-the-token-workflow),
after every server and client runs 0.2.0.

### Roll back to 0.1.x

The [rollback](#roll-back) steps apply until the first job with a named
workload identity runs. When a server renews such an identity it writes a Raft
entry that a 0.1.x server cannot apply, and a 0.1.x server stops when it reads
one. After that point, recover with a snapshot taken before the upgrade.

## Upgrade from 0.2.x to 0.3.0

0.3.0 adds the optional `http_allowed_hosts` setting, which is off unless set.
See [Allowed Host names](#allowed-host-names).

### Check before you upgrade

Each of these can stop a running job or script from working after the upgrade.
The full list is under "Breaking changes" and "Security" in the
[changelog](../../CHANGELOG.md).

Set these on the clients before upgrading them. 0.2.3 accepts both settings:

- **Templates that read Consul.** A template in a task without a Consul token
  of its own no longer reads Consul with the client's token. If any job relies
  on that, set `use_client_consul_token = true` in the client `template` block.
  See [Workload identity](workload-identity.md).
- **Templates that call `plugin` or `writeToFile`.** A client `template` block
  that does not set `function_denylist` now keeps the default denylist, which
  blocks both functions. To keep allowing them, set `function_denylist = []` in
  that block.

Check these in job files, tasks and policies:

- **Consul services that set `kind`.** Earlier releases ignored the field with
  a warning. A job is now refused at submit if `kind` is not a gateway kind, or
  if it is a gateway kind on a service with a Connect `sidecar_service`.
- **Tasks that read services with their workload identity.** The identity can
  read service registrations in its own namespace only. To read another
  namespace, attach an ACL policy to the job that grants `read-job` there. The
  HTTP API uses the `default` namespace when a request names none, so a task in
  another namespace must name its own. Templates are not affected.

Check these in scripts:

- **`wander operator api` with a piped body.** The body is read only when `-X`
  is `POST`, `PUT` or `PATCH`. Add `-X POST` to commands that relied on the
  body alone.
- **Listing root keys.** With ACLs enabled, `wander operator root keyring list`
  and `GET /v1/operator/keyring/keys` always need a management token.
- **Parsed command output.** The `Build` column of `server members` and the
  `Version` column of `node status -verbose` are now `Wander Version` and show
  the Wander release. The `-json` and `-t` output is unchanged.

The sections below cover the changes to the HTTP API.

### Cross-site writes through the HTTP API

The HTTP API now refuses a request that changes state when a browser sends it
from another origin. The agent answers `403`. It logs a warning for the first
refusals and then at most one per second, and logs further ones at debug level.
The rule applies to every method except `GET`, `HEAD` and `OPTIONS`, and also to `GET`
on the two client garbage collection routes, `/v1/client/gc` and
`/v1/client/allocation/<id>/gc`. A request is refused when its `Sec-Fetch-Site`
header is `cross-site` or `same-site`, or, without that header, when its
`Origin` header names a host other than the one in `Host`. The web UI keeps its
own rule.

The check on `GET` does not cover every browser. A browser sends neither header
with a simple `GET`, such as an image load, to an agent that it reaches over
plain HTTP at an address other than `localhost`. A page can still start a
garbage collection that way. The effect is limited to the garbage collection of
terminal allocations.

Clients that send neither header are not affected. These include the `wander`
CLI, the Go `api` package and `curl`.

The rule affects the following:

- A web page on another origin that writes through the API, including variable
  writes through `/v1/var/`. This includes requests that only read but use
  `POST`, such as search, job parse, job validate and job plan. Cross-origin
  `GET` requests behave as before unless origins are listed, as described
  below.
- A browser that reaches the agent over plain HTTP through a proxy that
  rewrites `Host`. List the origin that the browser uses.
- Local development of a web application on another `localhost` port. List
  that origin.

To allow an origin, list it in the agent configuration and restart the agent.
A reload does not apply the change. Set the option only after the agent runs
0.3.0, and remove it before a rollback, because 0.2.x refuses to start with a
configuration key that it does not know.

```hcl
http_api_cors_allowed_origins = [
  "https://dashboard.example.com",
  "http://localhost:3000",
]
```

Write each value as a browser sends it, `scheme://host[:port]`, in lower case,
with no path and no default port. Write a non-ASCII host in its punycode
(`xn--`) form. The agent refuses to start with any other value, and
`wander config validate` reports it.

The option does two things for the listed origins. It lifts the refusal above,
and it restricts the CORS response headers to them. The routes that send CORS
headers are `/v1/vars`, `/v1/var/`, `/v1/client/fs/`, `/v1/client/allocation/`,
`/v1/client/stats` and `/v1/client/metadata`. Without the option every origin
may read them, as in 0.2.x. With it, a browser on an origin that is not listed
cannot read the responses, so list every origin that reads these routes, not
only those that write. A preflight for `PUT` or `DELETE` on `/v1/var/` is
granted only to a listed origin. The option does not cover the `alloc exec`
WebSocket, which keeps accepting same-origin connections only.

`http_api_cors_allowed_origins = ["*"]` turns the check off, so that any web
page can change state through the agent. The agent logs a warning at start.

### Request methods

- Allocation restart, `/v1/client/allocation/<id>/restart`, accepts `PUT` and
  `POST` only and answers `GET` with `405`.
- The two client garbage collection routes accept `GET`, `PUT` and `POST` and
  answer other methods with `405`, with two exceptions. A cross-site request
  with a method other than `HEAD` or `OPTIONS` is refused with `403` first, and
  a CORS preflight on the allocation route is answered by the CORS layer
  without running anything. The `api` package now sends `PUT`.

### List filters for tokens that cannot read the object

A `filter` expression on a list request is evaluated only on fields the token
may read. For jobs, a token with `list-jobs` but not `read-job` in the job's
namespace cannot filter on:

- task configuration, environment and metadata, group metadata, scaling
  policies, volume mount flags, templates, artifacts, secrets and the dispatch
  payload
- a service's address, tags, canary tags, tagged addresses and metadata
- a check's path, headers, body, command, arguments, gRPC service name and TLS
  server name
- Connect sidecar tags and metadata, proxy configuration, expose paths, gateway
  bind addresses, ingress host names and the SNI name of a linked service
- the URLs of links in the job's `ui` block

A filter that names one of these fields fails with `400` and names the field.
Grant `read-job`, or filter on a field the list response returns. Tokens that
may read the job, management tokens and clusters without ACLs are not affected.

Known limit: port labels stay filterable. The port label generated for an
exposed check is `svc_<service>_ck_<hash>`, where the hash covers the check's
definition, so a token with `list-jobs` can test a guess of a check's path by
filtering on the label that guess would produce. It cannot read the path.

## Upgrade from 0.3.0 to 0.3.1

In earlier releases, a job file without a `namespace` line that was submitted
with `-namespace` or `NOMAD_NAMESPACE` got a scaling policy filed under
`default`. Jobs with the same ID in several namespaces could share one policy.
0.3.1 files each policy under the namespace of its job.

- Nothing changes until every server of the region runs 0.3.1. After that, the
  leader corrects the stored policies once. Jobs are not restarted and get no
  new version.
- A policy keeps its ID, except where several jobs shared one. There the job
  that is really in `default` keeps the ID, and each other job gets a policy of
  its own.
- An autoscaler that looks in `default` for a policy of another namespace has to
  look in that namespace afterwards.
- A job that lost its policy to a job of the same ID in another namespace gets
  it back. The correction also removes policies that no job holds.

An agent stopped by SIGINT or SIGTERM now exits with status 130 or 143, where it
used to exit with 1. The packaged systemd unit lists both as success, so a stop
is no longer recorded as a failure. If you maintain your own unit, add
`SuccessExitStatus=130 143` to get the same result. Without the line, the unit
acts as before. With it, `Restart=on-failure` does not restart an agent that
someone ends with `kill`.

### Roll back to 0.3.0

The [rollback](#roll-back) steps apply until the servers log
`filed scaling policies under the namespaces of their jobs`. The correction is a
Raft entry that a 0.3.0 server cannot apply, and a 0.3.0 server stops when it
reads one. Once the entry has been compacted into a snapshot, a 0.3.0 server
starts, but its scaling policies drift from those of the other servers. In both
cases, recover with a snapshot taken before the upgrade. A cluster without a job
as described above never gets the entry.

## Upgrade from 0.3.x to 0.4.0

Agents check for new Wander releases about once a day, unless you turn the check
off. In earlier releases the check was off by default. Each agent sends its
version, operating system, architecture and role to
`https://updates.openwander.org`, with a random ID, and logs a line when a newer
release exists or a security advisory affects it.
[Update check](update-check.md) lists every field and setting.

- An existing `disable_update_check = true` still turns the check off.
- To turn it off before the first check, add that line to the configuration of
  each agent before you upgrade it. Earlier releases accept it too.
- An agent without internet access works as before. The failed check is logged at
  debug level.

A job file may set `memory_max = -1` in `resources`: with memory oversubscription
enabled, the task keeps its reserved `memory` and has no hard limit. The `docker`,
`exec` and `java` drivers apply it. Upgrade the clients before you use it. An older
client limits such a task to its `memory`.

A `group` in a batch or sysbatch job may set `max_run_duration`, such as `"6h"`.
When an allocation has run that long, the client kills all of its tasks and marks
it `complete` with the description `allocation exceeded max_run_duration`. It is
not rescheduled.

- The time counts from when the client first runs the allocation. Image and
  artifact downloads count, and so do prestart and poststart tasks. A restart of a
  task or of the client agent does not start it again.
- Poststop tasks do not run after the limit has ended the allocation.
- A job update that changes only the limit applies to running allocations, from
  their original start.
- In a service or system job the field has no effect, and registration returns a
  warning.
- With `publish_allocation_metrics`, the client publishes
  `nomad.client.allocs.max_run_duration.configured_seconds` and
  `nomad.client.allocs.max_run_duration.remaining_seconds`.

Upgrade the clients before you rely on the limit, because an older client does not
apply it. A job that sets `max_run_duration`, or `identity` blocks in a
`sidecar_task`, is refused with status 503 until every server in the region runs
0.4.0. Earlier releases ignored both with a warning, so check your job files for
them before you start the upgrade.

`wander job dispatch -priority` is refused with status 503 in the same way.

The client block has two new options. Upgrade the servers first: a server region
with an older server in it ignores `node_max_allocs` until the client restarts
after the upgrade.

- `node_max_allocs` limits how many allocations may run on the node at once,
  system jobs included. The default is 0, no limit. Lowering it does not stop
  allocations that already run, but a job update can then move them.
  `wander node status <id>` shows the limit.
- `default_ineligible = true` registers a new node as ineligible for scheduling.
  A node the servers already know keeps its eligibility, also when its agent
  restarts. A node that was garbage collected counts as new.

An ACL policy can grant two operations that needed a management token:

```hcl
operator {
  policy       = "read"
  capabilities = ["snapshot-save", "keyring-rotate"]
}
```

- `snapshot-save` allows `wander operator snapshot save`. A snapshot contains every
  ACL token, so treat a token with this capability like a management token.
  Restoring a snapshot still needs a management token.
- `keyring-rotate` allows `wander operator root keyring rotate`. The other keyring
  commands still need a management token.
- `policy = "write"` includes neither, unlike in Nomad, so that existing tokens do
  not gain them in the upgrade.
- If you leave out `policy`, every server in every region must run 0.4.0. Clients
  on earlier releases refuse a token with such a policy, so keep `policy` in place
  until they are upgraded.
- Earlier releases ignored `capabilities` in an `operator` block. Check your
  policies for it before the upgrade, because it takes effect then.

`wander acl policy self` lists the policies of the current token or workload
identity. It uses `GET /v1/acl/policy/self`, so a policy named `self` can no longer
be read by name.

## Roll back

If a binary replacement fails before incompatible state has been written:

1. Stop the affected Wander agent.
2. Restore the retained Nomad 1.6.5 or previous Wander executable.
3. Start the agent with the unchanged configuration and data directory.
4. Wait for it to rejoin and verify cluster health before rolling back another
   node.

The release gate rehearses rollback to Nomad 1.6.5 after a Wander rolling
upgrade. A snapshot restore is a disaster-recovery action, not the first
rollback step.

Once an admission record exists, an older binary cannot read the cluster's
snapshots either. See
[downgrade limits](admission-controllers.md#downgrade-limits) before the first
admission controller is configured.

Once a dynamic host volume or claim exists, an older binary cannot read the
cluster's snapshots, so this rollback no longer applies. See
[downgrade limits](dynamic-host-volumes.md#downgrade-limits) before creating
the first volume. Rolling back from 0.2.0 to 0.1.x has its own limit, described
in [Roll back to 0.1.x](#roll-back-to-01x). So has rolling back from 0.3.1 to
0.3.0, described in [Roll back to 0.3.0](#roll-back-to-030).

## Back up and restore

Create an atomic Raft snapshot from the leader:

```shell
wander operator snapshot save backup.snap
```

Use `-stale` only during a leader outage when a potentially stale snapshot is
better than no snapshot. Record the Wander version, configuration, TLS files,
encryption key material, plugins, and external Consul/Vault data separately;
they are not all contained in the Raft snapshot.

Test snapshots by restoring them into an isolated recovery cluster. Restore is
a low-level operation intended for disaster recovery and should target a fresh
cluster with no concurrent workload changes:

```shell
wander operator snapshot restore backup.snap
```

After restore, verify leader/quorum health, ACL access, namespaces, variables,
jobs, evaluations, deployments, and client re-registration before accepting
traffic.

## Known limitations

- Only open-source Nomad 1.6.5 is a supported Nomad migration source. A
  cluster on a later Nomad version cannot be migrated in place.
- Preview builds are not the stable drop-in release.
- Wander servers run on Linux. Clients run on Linux, macOS and Windows. The
  test suites run on Linux only.
- GitHub Releases is the authoritative source for archives and native
  `.deb`/`.rpm` packages; there are no dedicated APT/YUM repositories yet.
- Existing compatibility identifiers such as `/v1/`, `X-Nomad-Token`,
  `.nomad` job files, and inherited `NOMAD_*` variables remain intentional.

## Troubleshooting

Start with the agent logs and these checks:

```shell
wander version
wander server members
wander node status
wander status
curl --fail --silent http://127.0.0.1:4646/v1/agent/self
```

- If the UI is unavailable, confirm the API responds, the `ui` stanza is not
  disabled, and browse to `/ui/`. The UI is served by the Wander binary.
- If the UI says disconnected, check browser network requests, TLS trust,
  reverse-proxy forwarding, ACL token validity, and API reachability.
- If a server does not rejoin during a rolling operation, stop and restore
  quorum before changing another server.
- If jobs cannot be read or changed, verify the selected namespace/region and
  the token's ACL capabilities.
- If logs or exec fail while other pages work, verify client reachability and
  reverse-proxy support for streaming responses and WebSocket upgrades.
- If a migration result differs from Nomad 1.6.5, stop the rollout, retain
  diagnostics with `wander operator debug`, and roll back the affected node.

Do not include ACL tokens, private keys, secrets, or unredacted debug archives
in public GitHub issues.
