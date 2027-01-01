# Wander integration cluster tests

Go tests that run against a real multi-node Wander cluster in Docker, for what
a single `agent -dev` cannot reach: clustering, discovery through Consul,
replication across servers, the Consul, Vault and OpenBao integrations on real
clients, and dynamic host volumes end to end.

```
consul-server-1..3   10.77.0.11-13   Consul servers, ACLs on, deny by default
consul-init          10.77.0.14      one-shot Consul setup (consul-init.sh)
vault                10.77.0.20      Vault dev server, root token "root"
vault-init           10.77.0.21      one-shot Vault setup (vault-init.sh)
openbao              10.77.0.22      OpenBao dev server, root token "root"
wander-server-1..3   10.77.0.31-33   Wander servers + local Consul agent
wander-client-1..3   10.77.0.41-43   Wander clients + local Consul agent + own dockerd
```

Clients 1 and 2 use Vault, and client 3 uses OpenBao through
`config/client-openbao.hcl`. The `vault_backend` client meta says which.

Servers and clients are given no join addresses. They find each other through
Consul, so a cluster that forms at all has exercised the Consul integration.

Consul's ACLs deny by default. Every Consul agent, the Wander servers and the
tests use the fixed management token in `compose.yml`. The Wander clients hold
the narrow `wander-client` token that `consul-init.sh` creates, and let
templates in tasks without a token of their own use it
(`use_client_consul_token`). The servers give tasks under a `consul` block and
every Consul service an identity, so `TestMain` creates the `nomad-workloads`
JWT auth method against server 1's JWKS, and its two binding rules, before
any test runs. The tasks rule only matches the default namespace.

The tests live in their own Go module, so Testcontainers and its dependencies
never reach the release binary.

## Running

```
make integration-cluster-test
```

Run it from the repository root. The target generates the templ templates,
builds `pkg/integration/wander` from this checkout for the host's architecture
with cgo (the exec driver needs it; `INTEGRATION_ARCH` overrides the
architecture), and runs `go test -tags integration` in this directory. `TestMain`
then builds the `wander-it-node:local` image around that binary, starts
`compose.yml` through Testcontainers, runs the tests and removes the stack,
including its volumes.

Requirements: a Linux host with Docker and cgroups v2 (the nodes run
privileged), Go and a C compiler; the target runs the pinned `templ` itself. Allow about
3 GB of RAM. The target needs about 15 minutes at most, and `go test` is given
35.

CI runs the suite in `.github/workflows/integration.yml` on `ubuntu-24.04`
(amd64) and `ubuntu-24.04-arm` (arm64), for pull requests that touch this
directory or the dynamic host volume code, nightly, and on dispatch. A failed
run uploads `integration/results/`.

After the binary is built, `go test -tags integration -count=1 -v ./...` in
this directory runs the tests alone.

**`TestMain` clears every `NOMAD_*`, `WANDER_*`, `CONSUL_*`, `VAULT_*` and
`BAO_*` variable before it starts**, and the API clients are built from
explicit addresses, so a shell configured for a real cluster cannot reach it
from here. Because `TestMain` starts the stack before `-run` filters any
test, a compile check is `go vet -tags integration ./...`, not `go test`.

When a test fails, every container's log is saved under `results/`, along
with the local Consul agent's log from each Wander node and dockerd's log from
each client, which the entrypoint writes inside the container.

## What the tests cover

| test | what it shows |
|---|---|
| `TestCluster_Formed` | 3 raft peers, a leader, 3 voters, autopilot healthy with failure tolerance 1, and 3 members alive advertising `build=1.6.5` |
| `TestCluster_ClientsReady` | 3 clients ready and eligible, with docker, exec and raw_exec healthy and the CNI bridge plugin fingerprinted |
| `TestVariables_Replicated` | a variable written through one server is read back from each server's own state with stale reads |
| `TestSystemJob_Deployment` | a system job's registration and its update each complete a deployment across the 3 clients, and every allocation ends on the new version, healthy |
| `TestConsul_AgentsRegistered` | the 3 servers (`nomad`, tags http, rpc, serf) and 3 clients (`nomad-client`) are registered in Consul and passing |
| `TestConsul_JobService` | a job's service registers one passing instance per client with its node's name in meta, and leaves the catalog when the job stops |
| `TestConsul_Template` | a template renders a Consul KV key and the `consul` service exactly as Consul's API reports them, and renders again when the key changes |
| `TestConsulLogin_TaskTemplate` | a task under a group `consul {}` block logs in to Consul and renders a key that only its role can read, and the clients' token cannot |
| `TestConsulLogin_Service` | a group service logs in with its own identity, holds a service-identity token while registered, and stopping the job deregisters it and logs the token out |
| `TestConsulLogin_Connect` | two Connect services, whose Envoy sidecars bootstrap with the services' own tokens, reach each other through an upstream once an intention allows it |
| `TestConsulLogin_Refused` | a task in a namespace no binding rule matches is refused its login and fails before it starts, with a `Consul: login refused` event |
| `TestVault_ClientsFingerprint` | every client reports `vault.accessible = true`, client 3 against OpenBao |
| `TestVault_TaskToken` | on a Vault client, a task renders a KV v2 secret with the token the servers derive for it; the token has the job's policy, the `wander-cluster` role and a TTL, and is revoked when the alloc stops |
| `TestVaultLogin` | for Vault at the default `jwt-nomad` mount and OpenBao at `jwt-openbao`, a task with a `vault_default` identity and `vault { role }` logs in, renders a KV v2 secret with the token, which carries the role's policy and the alloc's ID, and logs in again with its renewed identity once the token reaches the role's 100s max TTL |
| `TestSecrets_DynamicLease` | a task reads Wander ACL credentials from Vault's nomad secrets engine through a `secret` block; the client renews the 20s lease past its TTL while the task runs, and revokes it when the job stops, which deletes the credentials |
| `TestWorkloadIdentity_VaultLogin` | Vault's JWT auth, reading the servers' JWKS, logs in a task's named identity (`aud = vault.io`, 1m TTL) with the role's policy, and logs in again with the token the client renews it to |
| `TestWorkloadIdentity_Discovery` | a server serves the OIDC discovery document for its `oidc_issuer`, naming the issuer, its JWKS URL and `EdDSA` |
| `TestSecrets_Providers` | on a Vault client, a task gets a Nomad Variable, a KV v2 secret and a secret from the `wander-it` plugin in its `env` and driver `config`; the plugin's `env` holds a Vault token from the variable, which the plugin hands back for an artifact header that reads the KV v2 secret |
| `TestSecrets_PluginReload` | a plugin copied into a client's secrets plugin directory is advertised after `agentctl reload`, and its attribute is gone after it is removed and the client reloads again |
| `TestSecrets_ClientRestartKeepsTask` | a client restarted while a running task's plugin is missing keeps the task running with a `plugin not found` event; once the plugin is back, a task restart gets a variable value changed meanwhile |
| `TestHostVolumes_PluginCreateDelete` | the mkdir plugin creates the directory on the chosen client, the node advertises it, and delete removes directory, record and advertisement |
| `TestHostVolumes_Register` | a hand-made directory is registered, becomes ready and keeps its marker |
| `TestHostVolumes_JobWritesThenReads` | an exec task writes through the mount, the data outlives it, and a later read-only job reads it and cannot write |
| `TestHostVolumes_StickyClaim` | with a volume of the same name on every client, five replacements of a sticky group keep node, volume and its one claim; the claim blocks the delete until `DeleteClaim` |
| `TestHostVolumes_NamespaceACL` | read, write, other-namespace and no token; a job in another namespace is not placed on the volume |
| `TestHostVolumes_ClientRestart` | a restarted client advertises its volume again with the data and the allocation intact |
| `TestHostVolumes_LeaderFailoverDuringDelete` | the leader stops during a delete; record and directory go and the plugin delete runs once |
| `TestHostVolumes_NodeDownForceDelete` | force is refused for a ready node and accepted for a down one; the left-over directory is an orphan and is removed |
| `TestHostVolumes_DeleteVersusDeregister` | each call is refused for the other kind; delete removes the directory and deregister keeps it |
| `TestHostVolumes_CreatePlacement` | a create with no node ID is placed by a `${node.unique.id}` constraint and a named pool; an empty pool and an impossible constraint give `no_eligible_node: node_pool=3` and `constraint=3`; a named node of another pool is 400 |
| `TestHostVolumes_ClientRestartWithACL` | a client restarted with client ACLs on (a drop-in file, removed in cleanup) advertises its volume again, the record is ready and the allocation is the same |
| `TestHostVolumes_NodeDownHoldsReplacement` | a sticky job's node goes down: the allocation is lost, the replacement is held with `missing compatible host volumes` and not placed on another node, and it runs on the same volume when the node returns |
| `TestHostVolumes_WaitingWriterPlaced` | a job waits for the single writer of a volume and is placed when the holder's job is stopped |
| `TestRunbook_Rehearsal` | the migration rehearsal of `docs/operations/dynamic-host-volumes.md`: a hand-made directory is registered, a job verifies its marker, the client restarts, a new run verifies it again, deregister keeps the directory, and a plugin-created volume is deleted with its directory; the test fails unless the committed specifications (`jobs/rehearsal-volume.hcl`, `jobs/rehearsal-create.hcl`, `jobs/rehearsal.wander.hcl`) and every command it runs appear in the document |

`nomad` and `nomad-client` are Wander's default Consul service names, kept so
1.6.5 clients still find upgraded servers. `TestConsulLogin_Connect` is the only
test that pulls images: Envoy and busybox from Docker Hub, pinned by digest,
into a client's own dockerd.

The host volume tests are the end-to-end evidence for the scheduling rows of the
dynamic host volume contract; see "End-to-end verification" in
`docs/compatibility/dynamic-host-volumes-provenance.md`.

## Rolling upgrade

```
make integration-upgrade-test
make integration-upgrade-test UPGRADE_FROM=0.3.2
```

Starts the same 3-server, 3-client cluster, with ACLs on, on a published
Wander release, 0.1.1 unless `UPGRADE_FROM` names another, runs jobs, and upgrades the servers one at a time and then
the clients one at a time to this checkout's build. It is a separate target and
build tag (`go test -tags 'integration upgrade' -run '^TestUpgrade'`), with its
own Compose project (`wander-integration-upgrade`) and image tag, so the
cluster suite never runs against a 0.1.1 stack and the two never collide. It
needs network access to github.com for the release, and about 15 minutes at most;
`go test` is given 40.

- **The release binary** is the release's `wander_<version>_linux_<arch>.zip`,
  downloaded over https by `upgrade/fetch-release.sh` into
  `pkg/integration/wander-<version>/`. It is checked against
  `upgrade/wander_<version>_SHA256SUMS`, which holds the amd64 and arm64 sums
  pinned in this repository. The sums file the release publishes is never
  trusted, and a mismatch fails the target; the binary is not built from
  source instead. The script also checks that the binary is a cgo build, which
  the exec driver needs.
- **The image overlay** `node/Dockerfile.upgrade` is built on
  `wander-it-node:local`. It keeps the checkout's binary at
  `/opt/wander/checkout/wander`, adds the release at `/opt/wander/release/wander`
  and points `/usr/local/bin/wander` at it. A node is upgraded in place, in
  `upgradeNode`: the symlink is pointed at the checkout's binary and the agent
  restarted with `agentctl restart`. No container is recreated, so
  `/var/lib/wander` (Raft data, node ID, client state and alloc directories),
  the Consul agent, dockerd and the published port all survive. The agent is
  stopped with SIGINT, and `leave_on_interrupt` is off, so a server keeps its
  Raft peer entry and a client leaves its tasks running.
- **`compose.upgrade.yml`** is used only from 0.1.1. It gives the clients a config without
  `host_volumes_dir` and `host_volume_plugin_dir`, which 0.1.1 rejects as
  unexpected keys. The test copies `config/client-host-volumes.hcl` into
  `/etc/wander` when it upgrades a client. Client 3 keeps the OpenBao file
  from `compose.yml`; 0.1.1 ignores its `jwt_auth_backend_path`.
- **The order** is followers, then the leader. While one server is still on
  0.1.1 the test stops it until an upgraded server leads, and starts it again
  before it checks the version gate, because a 0.1.1 server has no host volume
  RPC and a request that reaches one, or its leadership, fails with an
  unknown-RPC error that only looks like a refusal. The gate counts a failed
  server too, so it is checked with the old server alive. A 0.1.2 leader's
  background host volume loops are refused by the gate as well while a 0.1.1
  server remains, which the server logs show and is expected.
- **Version detection.** The serf `build` tag and the node `nomad.version`
  attribute read `1.6.5` on both versions. The test reads the version from
  `agent/self` (through the API on servers, through `curl` in the container on
  clients, which have ACLs off) and, for servers, the `wander_version` serf tag
  that only 0.1.2 builds gossip.

| test | what it shows |
|---|---|
| `TestUpgrade_Rolling` | the cluster starts on 0.1.1 with ACLs and running jobs; after each server step there is a leader, a healthy autopilot, the same voters, a raft index that has not gone back and the same running allocs with no task restarted; host volume create and register are refused with 503 while a server is on 0.1.1 and leave no record; with all servers on 0.1.2 and clients on 0.1.1 the jobs keep running, a new job is placed and a create is recorded as failed with `no_eligible_node: plugin_unhealthy=3`; each client keeps its node ID and allocs while it upgrades; at the end a plugin-created volume is written and read back by exec jobs and the bootstrap token still works |
| `TestUpgrade_MixedVersions` | runs from any release but 0.1.1. With an old leader and one upgraded server, with an upgraded leader and one old server, and with every server upgraded, a variable write, a node drain and a garbage collection succeed, and all three servers then hold the same jobs, nodes with their last drain, allocs and variables; a job with a field the release does not know is refused with 503 until every server is upgraded; tasks are not restarted when a client is upgraded; a server that lost the leadership and one that holds it each stop within 10 seconds |

## Design notes

- **The tests reach Wander, Consul, Vault and OpenBao on published ports**, not
  on the `10.77.0.0/24` addresses, so they do not depend on the host routing to
  the Compose network.
- **Both Vault integrations run side by side.** For the token integration,
  `vault-init.sh` writes the `wander-server` policy, the `wander-cluster` role
  and a server token with a fixed ID, so `config/server.hcl` stays static. The
  servers derive those tokens from Vault, so `jobs/vault-secret.wander.hcl` is
  constrained to `vault_backend = "vault"`. For the login, `TestVaultLogin`
  sets up JWT auth on each backend with its root token. The servers set no
  `default_identity`, which would add `vault_default` to every task with a
  `vault` block and move the token integration's job onto the login; the login
  job declares the identity itself, and server and agent unit tests cover the
  injection.
- **The test jobs use raw_exec** with a script check, so they pull no images.
  Templates render into `local/`, since the fs API refuses to read `secrets/`.
  Jobs that mount a dynamic host volume use **exec** instead: raw_exec cannot
  mount volumes, and exec mounts with its chroot and pulls no image.
- **ACLs are on for the whole stack**, on the servers. `TestMain` bootstraps
  once after the stack is up and gives every client in `servers` the management
  token, so the other tests run as management unchanged; the ACL tests build
  clients for their own tokens with `newClient(serverAddrs[...], token)`. A
  second stack would double the memory and the boot time. Clients keep ACLs off
  so their health and metrics endpoints answer a plain `curl` inside the
  container, and their health check is `/v1/status/leader`, which needs no
  token.
  `TestHostVolumes_ClientRestartWithACL` is the one exception: it writes
  `/etc/wander/acl.hcl` on one client, which the agent reads along with
  `client.hcl`, and removes it and restarts the agent in `t.Cleanup`.
- **The plugin delete count is read from the client's Prometheus counter**
  (`client_host_volume_plugin_operation`, `operation="delete"`) inside the
  container, before and after, because the in-memory sink resets every
  interval. Do not restart that client during such a test.
- **Failure tests restore the cluster in `t.Cleanup`** (`agentctl start`, then
  three voters, a healthy autopilot and three ready clients), so the formation
  tests pass in any order.
- **The node image is built from the checkout's binary.** The Dockerfile copies
  `wander` from the build context, and the Consul, Vault, OpenBao and Debian
  images are pinned by digest. All four digests are multi-architecture indexes,
  so the same suite runs on amd64 and arm64.
- **The agent is supervised, not PID 1**, so later failure tests can
  `agentctl stop|kill|start|restart` it without taking the container (and its
  Consul agent and dockerd) with it. `agentctl reload` sends SIGHUP, which
  fingerprints the plugins again.
- **The node image installs the `wander-it` secrets plugin**
  (`node/secrets-plugin`) in `/usr/local/lib/wander/plugins/secrets`, the
  secrets directory of the clients' `common_plugin_dir`. It is outside
  `/var/lib/wander`, so it stays root-owned and not writable by others, which
  the client requires.
- **Clients run their own dockerd.** A shared host socket breaks alloc-dir bind
  mounts and bridge-mode netns paths, and each client's dangling-container
  reconciler kills the other clients' containers.
- **Consul node IDs come from the hostname.** A recreated node gets a fresh
  Consul agent; with a random ID, the Consul servers refuse it as a rename of
  the still-registered node and drop everything it registers.
- **cgroups v2 nesting:** the entrypoint moves every process into a leaf and
  enables all controllers on the container's cgroup root before anything else
  starts. If it cannot, the node refuses to boot rather than come up with the
  exec driver and docker silently broken.
