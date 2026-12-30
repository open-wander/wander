## UNRELEASED

## 0.3.2 (December 30, 2026)

BUG FIXES:

* client: Fixed a bug where stopping a task, or shutting down a dev agent, waited for the task's chroot to be built completely [[GH-404](https://github.com/open-wander/wander/pull/404)]
* plugins: Fixed a crash of the agent when an external plugin wrote a JSON line to stderr that was not a log entry. The line is now logged as plain text [[GH-403](https://github.com/open-wander/wander/pull/403)]
* vault: Fixed a bug where shutting down a server or changing its Vault configuration waited for requests to an unreachable Vault to time out [[GH-404](https://github.com/open-wander/wander/pull/404)]

## 0.3.1 (December 30, 2026)

IMPROVEMENTS:

* agent: An agent stopped by SIGINT or SIGTERM exits with status 130 or 143, and the packaged systemd unit counts both as success. In earlier releases the status was 1 and systemd recorded every stop as a failure. A unit without `SuccessExitStatus=130 143` acts as before. [[GH-379](https://github.com/open-wander/wander/pull/379)]

BUG FIXES:

* csi: The periodic garbage collection skips a plugin that is in use. In earlier releases the leader wrote a Raft entry and logged `csi raft apply failed` for each such plugin every five minutes. [[GH-379](https://github.com/open-wander/wander/pull/379)]
* scaling: A scaling policy is filed under the namespace of its job. In earlier releases the policy of a job file without a `namespace` line, submitted with `-namespace`, was filed under `default`, where jobs with the same ID could share one policy. The leader corrects existing policies once, after every server in the region runs this release. An autoscaler that reads such a policy from `default` has to read it from the job's namespace. [[GH-379](https://github.com/open-wander/wander/pull/379)]
* server: Submitting an unchanged job with a `scaling` block no longer creates a new job version. [[GH-379](https://github.com/open-wander/wander/pull/379)]
* ui: A node in the search results links to its page. In earlier releases the link used the node's name, which leads nowhere. [[GH-379](https://github.com/open-wander/wander/pull/379)]
* ui: The file preview shows quotes and non-ASCII text in HCL, JSON and shell files as they are in the file. In earlier releases quotes were shown as `&quot;`. [[GH-379](https://github.com/open-wander/wander/pull/379)]

NOTES:

* scaling: If a cluster has scaling policies filed under the wrong namespace, servers cannot be rolled back to 0.3.0 after the leader has corrected them. Take a snapshot before the upgrade. [[GH-379](https://github.com/open-wander/wander/pull/379)]

## 0.3.0 (December 28, 2026)

FEATURES:

* cli: Added `wander operator migrate export` and `wander operator migrate keygen`. Export reads namespaces, node pools, ACL policies and roles, variables, host and CSI volume registrations and jobs from a source cluster through its HTTP API and writes them to one age-encrypted file, encrypted to a passphrase or to a post-quantum hybrid public key. An export encrypted to a public key must be signed with an Ed25519 signing key from `keygen -signing`, given with `-sign-key`; the signature covers the whole export and is stored inside the encryption. The source token is read from `-source-token-file`, which must not be readable by group or others, or from `WANDER_MIGRATE_SOURCE_TOKEN`, and is never taken on the command line. Each response from the source is limited to 64 MiB and the export to 512 MiB. ACL tokens and CSI volume secrets are listed but never exported [[GH-285](https://github.com/open-wander/wander/pull/285)]
* cli: Added `wander operator migrate push`. Push decrypts an export, checks it, and creates the namespaces, node pools, ACL policies and roles, variables, and host and CSI volume registrations that the target cluster lacks. An export encrypted to a public key is accepted only with `-verify-key` and a signature that verifies with it; an export encrypted to a passphrase may be unsigned, and is checked when `-verify-key` is given. The signature is verified before anything is decoded or sent, and an export larger than 512 MiB is refused. It never overwrites an existing object. Jobs are registered only when named with `-job` or with `-jobs all`, and replaced only with `-update-jobs`. `-dry-run` reports what would change without writing anything. Names from the export are printed with control characters escaped [[GH-287](https://github.com/open-wander/wander/pull/287)]
* client: Secrets come from custom provider plugins installed in the `secrets` directory of the new `client.common_plugin_dir`, which defaults to `<data_dir>/common_plugins`. Plugins are fingerprinted when the client starts and on reload, and fetched one at a time after the built-in providers' secrets when a task starts. [[GH-328](https://github.com/open-wander/wander/pull/328)]
* client: Tasks fetch secrets from the built-in `nomad` and `vault` providers when they start, and `${secret.<name>.<key>}` is replaced in task `env`, driver `config`, artifact `source`, `options` and `headers`, task service `tags` and `canary_tags`, and `volume_mount` `destination`. A missing or denied secret leaves the task pending with a `Missing` event until it can be read. Secret values are redacted from artifact download errors, including their URL-encoded forms. [[GH-315](https://github.com/open-wander/wander/pull/315)]
* client: The leases of dynamic `vault` secrets are renewed while the task runs and revoked when it stops. A lease that can no longer be renewed gives the task an event, and the next task start fetches the secret again. [[GH-315](https://github.com/open-wander/wander/pull/315)]
* consul: Tasks and Consul services can log in to Consul's JWT auth method with workload identities, so servers need no Consul token that creates tokens. The agent `consul` block gains `task_identity`, `service_identity`, `task_auth_method` and `service_auth_method`, tasks gain a `consul` block, and services an `identity` block. A task's token reaches its templates, `secrets/consul_token`, `CONSUL_TOKEN` and `CONSUL_HTTP_TOKEN`, and a service registers itself, its checks and its Connect sidecar with its own token. See `docs/operations/workload-identity.md`. [[GH-258](https://github.com/open-wander/wander/pull/258)]
* jobspec: Jobs, groups and tasks accept the `secret` block in HCL2 and the API. Job and group secrets are copied into each task after the task's own, submission validates secrets with Nomad's rules and messages and places each group only on clients that report every secrets provider its tasks use, and any change to a task's secrets is a destructive update. [[GH-305](https://github.com/open-wander/wander/pull/305)]

BREAKING CHANGES:

* api: A job list filter on service tags or addresses, such as `any TaskGroups as g { any g.Services as s { "web" in s.Tags } }`, fails with status 400 for a token that has `list-jobs` but not `read-job` in the job's namespace. Grant `read-job`, or filter on a field that the list response returns. [[GH-356](https://github.com/open-wander/wander/pull/356)]
* api: A list request across all namespaces whose filter names a field restricted to readers fails with status 400 when the token may only list one of the namespaces it reaches. Put a term such as `Namespace == "<name>" and` before the restricted field. A filter on a CSI volume's mount flags sees the redacted value that a volume read returns. [[GH-340](https://github.com/open-wander/wander/pull/340)]
* api: A web page on another origin that writes through the HTTP API, including variable writes through `/v1/var/` and `POST` requests to search, job parse, validate and plan, receives 403 unless its origin is listed in the new agent option `http_api_cors_allowed_origins`. See "Upgrade from 0.2.x to 0.3.0" in the operations runbook before upgrading. [[GH-337](https://github.com/open-wander/wander/pull/337)]
* api: `/v1/client/allocation/<id>/restart` accepts `PUT` and `POST` only. Other methods receive 405. [[GH-337](https://github.com/open-wander/wander/pull/337)]
* cli: Removed the `wander sentinel` commands, the `/v1/sentinel/policies` and `/v1/sentinel/policy/` HTTP endpoints, which now answer 404, and `SentinelPolicies` from the `api` package. Wander has no policy engine, so they always failed with "Enterprise only". [[GH-235](https://github.com/open-wander/wander/pull/235)]
* cli: The `Build` column of `server members` is now `Wander Version` and shows the Wander release of each server, or unknown when a server does not report one. The `Version` column of `node status -verbose` is now `Wander Version` and shows the Wander release of each client. Scripts that parse these columns need updating. The raw `build` tag is still listed under `server members -verbose`, and `-json` and `-t` output are unchanged. [[GH-304](https://github.com/open-wander/wander/pull/304)]
* cli: `wander operator api` no longer reads a request body from piped input unless `-X` is POST, PUT or PATCH. Scripts that piped a body without `-X` must add `-X POST`. The method is now upper-cased before it is sent. [[GH-308](https://github.com/open-wander/wander/pull/308)]
* client: Templates in a task without a Consul token of its own no longer read Consul with the client's Consul token unless the client sets `client.template.use_client_consul_token = true`. Set it on clients before upgrading if any job reads Consul in a template. [[GH-258](https://github.com/open-wander/wander/pull/258)]
* consul: A job is refused at submit if a Consul service sets `kind` to anything but a gateway kind, such as `connect-proxy`, or sets a gateway kind and has a Connect `sidecar_service`. Earlier releases ignored `kind` with a warning, so check job files for both before upgrading. [[GH-370](https://github.com/open-wander/wander/pull/370)]
* server: The plain RPC and first multiplexing connection modes on the server RPC port are refused unless `limits { rpc_legacy_modes = true }` is set. Wander agents do not use these modes. The setting is read at start. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* services: A workload identity may list and read service registrations in its own namespace only. Reading another namespace needs an ACL policy attached to the job that grants `read-job` in that namespace. In earlier releases a workload identity could read the services of every namespace. The HTTP API uses the `default` namespace when a request names none, so a task outside `default` that reads services with its workload identity must pass its own namespace. Templates are not affected. [[GH-367](https://github.com/open-wander/wander/pull/367)]

SECURITY:

* acl: A workload identity receives the ACL policies attached to its own job only. In earlier releases it also received the policies attached to any job whose ID began with its own job ID. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* acl: An update to an auth method that changes only its configuration, such as signing keys, the JWKS URL, the issuer or the claim mappings, is stored. In earlier releases such an update was dropped and the previous trust settings stayed in force. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* agent: Credentials are hidden in `/v1/agent/self` (Consul auth, cloud auto-join options, the Circonus submission URL), in the retry-join log line, in the pprof command line and in the environment returned by `/v1/agent/host`. The auth method list returns the stored hash to management tokens only. [[GH-369](https://github.com/open-wander/wander/pull/369)]
* api: For a token that may list jobs but not read them, list filters can no longer select a service's address, tags, canary tags and tagged addresses, a check's path and gRPC service name, a Connect sidecar service's tags, a Connect expose path, or a gateway's bind address. A `filter` expression that names one of these fields fails with status 400 and names the field. Tokens that may read the job, management tokens and clusters without ACLs filter on these fields as before. [[GH-356](https://github.com/open-wander/wander/pull/356)]
* api: For a token that may list jobs but not read them, list filters can no longer select the URL of a link in a job's `ui` block, the host names of an ingress gateway service, the SNI name of a terminating gateway's linked service, or a check's TLS server name. A `filter` expression that names one of these fields fails with status 400 and names the field. Tokens that may read the job, management tokens and clusters without ACLs filter on these fields as before. [[GH-358](https://github.com/open-wander/wander/pull/358)]
* api: List filters can no longer select fields that the list response does not return and the caller may not read. A `filter` expression that names such a field fails with status 400 and names the field. For every caller this covers a node's secret ID, an allocation's signed identity tokens, a job's Vault and Consul tokens, a CSI volume's secrets, a variable's encrypted data and an evaluation's leader token. For a token that may list jobs or CSI volumes but not read them it also covers task configuration, environment, templates, artifact sources and headers, check commands, headers and bodies, the dispatch payload, scaling policies, group, task and service metadata, volume mount flags, and a CSI volume's parameters, context, allocations and claims. Filters on other fields return the same results as before. [[GH-340](https://github.com/open-wander/wander/pull/340)]
* api: Request sizes and durations are bounded: JSON request bodies at 64 MiB, the allocation restart body at 1 MiB, the exec handshake at 1 MiB and one minute, exec frames at 16 MiB, and CPU profile and trace captures at 600 seconds. A job may ask for at most 1,000,000 allocations in total; an existing job above that keeps running and can be scaled down. The task API server closes idle connections after five minutes. [[GH-369](https://github.com/open-wander/wander/pull/369)]
* api: The agent refuses requests that change state (methods other than `GET`, `HEAD` and `OPTIONS`) when a browser sends them from another origin, with status 403 and a warning in the agent log. Clients that send no `Origin` header, such as the CLI, the `api` package and curl, are not affected. On `/v1/client/gc` and `/v1/client/allocation/<id>/gc` the check also applies to `GET`, and `OPTIONS` and `HEAD` no longer run a garbage collection. [[GH-337](https://github.com/open-wander/wander/pull/337)]
* api: `/v1/jobs/parse` refuses a request body larger than 4 MiB and a job specification nested deeper than 10,000 levels, with a 400 response that names the limit. In earlier releases a single parse request could exhaust the memory or the stack of the agent. The command line is not limited. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* api: The event stream, agent monitor and task log responses carry `X-Content-Type-Options: nosniff`. [[GH-375](https://github.com/open-wander/wander/pull/375)]
* client: A client `template` block that does not set `function_denylist` now keeps the default denylist (`plugin`, `writeToFile`) instead of allowing every template function. Jobs whose templates call those functions fail to render on such clients after the upgrade; set `function_denylist = []` in the client `template` block before upgrading to keep allowing them. [[GH-329](https://github.com/open-wander/wander/pull/329)]
* client: A secret's `env` never gives a secrets plugin loader, shell, language runtime or tool configuration variables such as `LD_PRELOAD`, `BASH_ENV` or `PATH`, and the task gets an event naming those dropped. Secrets plugins that users other than root or the agent's user own or can write, and every plugin of a directory that group or others can write, are not run. [[GH-328](https://github.com/open-wander/wander/pull/328)]
* client: The file system API reads, lists and stats files by walking the path one component at a time from the allocation directory, so a symbolic link changed during a request cannot lead outside it, and compares the protected `secrets` and `private` directories by file identity. On Windows a junction inside an allocation directory is not followed. [[GH-369](https://github.com/open-wander/wander/pull/369)]
* client: The legacy `function_blacklist` option of the client `template` block is enforced again when `function_denylist` is not set. [[GH-329](https://github.com/open-wander/wander/pull/329)]
* config: The agent option `http_allowed_hosts` lists the host names the agent's HTTP listener answers to, as a defence against DNS rebinding. When it is set, a request whose `Host` header names any other host receives status 421 and a warning in the agent log. Requests whose `Host` is an IP address, `localhost`, or a name from the agent's own `advertise.http` or HTTP bind address are always served, and ports are ignored. The option is off unless set, and takes effect on restart. See "Allowed Host names" in the operations runbook. [[GH-354](https://github.com/open-wander/wander/pull/354)]
* connect: The Envoy bootstrap reads its Consul token from `secrets/si_token` instead of its command line, so `secrets/.envoy_bootstrap.cmd` no longer holds it, and runs with only the group's `NOMAD_*` variables, the Consul TLS and namespace settings and, for a proxy without a token of its own, the client agent's `CONSUL_HTTP_TOKEN` and `CONSUL_HTTP_TOKEN_FILE`, which `secrets/.envoy_bootstrap.env` leaves out. Earlier versions passed the client agent's whole environment, including any tokens in it, to the bootstrap and saved it in `secrets/.envoy_bootstrap.env`. [[GH-258](https://github.com/open-wander/wander/pull/258)]
* csi: A new volume claim is refused when the allocation is in a different namespace from the volume. In earlier releases a token with `csi-mount-volume` in one namespace could record a claim on that namespace's volume for an allocation of another namespace. [[GH-372](https://github.com/open-wander/wander/pull/372)]
* csi: Registering or creating a CSI volume checks the `csi-write-volume` capability in the namespace of each volume. In earlier releases only the namespace of the request was checked, so a token with that capability in one namespace could register, create or change a volume in another by naming it in the request body. [[GH-367](https://github.com/open-wander/wander/pull/367)]
* csi: `CSIVolume.CreateSnapshot` accepts a plugin ID other than the volume's only when that plugin runs the driver the volume records. In earlier releases the volume's stored secrets were sent to whichever plugin the request named. [[GH-372](https://github.com/open-wander/wander/pull/372)]
* drivers: A task's arguments are no longer written to the driver logs. In earlier releases the `exec` and `java` drivers wrote them to `executor.out` in the task directory at every log level, where a token that may read the allocation's files could read them, and the `docker`, `qemu` and `raw_exec` drivers wrote them to the client log at debug or trace level. Files written by earlier releases keep them until the allocation is garbage collected. [[GH-375](https://github.com/open-wander/wander/pull/375)]
* event stream: A subscription to the wildcard namespace delivers an event only when the ACL token may read jobs in the namespace of that event. In earlier releases a token that could read jobs in one namespace received job, allocation, evaluation, deployment and service events of every namespace. [[GH-366](https://github.com/open-wander/wander/pull/366)]
* event stream: An open subscription ends when a change to an ACL role removes the token's access, and a subscription made with a differently spelt token ends when that token is deleted. A stream that fails authentication ends after its error. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* jobs: Job registration, plan and validation check the ACL token before the admission checks run, so a token without the capability receives a permission error and no validation detail. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* keyring: With ACLs enabled, listing root keys (`GET /v1/operator/keyring/keys`, `wander operator root keyring list`) now always requires a management token. Before, a request without a token was answered when it reached a server through the HTTP API, over a connection without TLS, or with `tls.verify_server_hostname` off. Scripts that list keys without a management token receive a permission denied error. A server that has not been upgraded keeps the earlier behaviour for the requests it answers. [[GH-334](https://github.com/open-wander/wander/pull/334)]
* scaling: Reading a scaling policy by ID checks the ACL token against the namespace of the job that holds the policy. A policy in a namespace the token may not read is reported as not found. In earlier releases a token with read access to one namespace could read a policy of any namespace if it knew the policy ID. [[GH-367](https://github.com/open-wander/wander/pull/367)]
* search: A prefix search in the wildcard namespace returns only objects in namespaces where the ACL token holds the capability for that object type. In earlier releases a token with access to one namespace received job, allocation, evaluation, deployment and CSI volume IDs of every namespace. Search returns a variable only when the token may list its path, as the variables list does. [[GH-366](https://github.com/open-wander/wander/pull/366)]
* server: A node drain update is recorded in the Raft log with the accessor ID of the ACL token, or the ID of the node, that started the drain, in place of the token or node secret itself. This takes effect once every server in the region runs Wander 0.3.1 or later. Until then, including in a region where every server runs 0.3.0, a drain update is still recorded with the credential that authorised it. [[GH-365](https://github.com/open-wander/wander/pull/365)]
* server: A node status update that sets a node to down, disconnected or initializing is refused unless the caller presents the node's secret. In earlier releases any caller that could reach the server RPC port could mark a node down by naming its ID. An update to ready without the secret is still accepted and is logged as a warning. The leader's own heartbeat expiry is not affected. [[GH-371](https://github.com/open-wander/wander/pull/371)]
* server: A reload (SIGHUP) that changes `tls.rpc_upgrade_mode` on a server with `tls.rpc` enabled now takes effect. Before, the agent reported the new value while the server kept accepting RPC connections without TLS and kept skipping the Raft peer certificate check. Turning upgrade mode off by reload now refuses peers that still connect without TLS; see "Change TLS settings on a running agent" in the operations runbook before doing so on a live cluster. [[GH-330](https://github.com/open-wander/wander/pull/330)]
* server: A server keeps a connection for a client node only when the caller presents the node's secret. In earlier releases a caller that named a node ID in a status update or an allocation query could have its connection used for requests meant for that node. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* server: A write request, other than a node drain update, is recorded in the Raft log without the ACL token, node secret or leader token that authorised it. In earlier releases that credential was stored in the log on every server and sent to followers during replication. Evaluations cancelled by the leader are no longer stored with the leader's ACL token. [[GH-364](https://github.com/open-wander/wander/pull/364)]
* server: An evaluation of the core type is accepted only from the leader itself. `Eval.Create`, `Eval.Update`, `Eval.Reblock` and `Alloc.UpdateDesiredTransition` refuse one from a caller, and `Job.Register` ignores an evaluation supplied in the request. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* server: The leader no longer returns core evaluations, or the leader's ACL token that they carry, from the `Eval.Dequeue` RPC to a caller on the network. In earlier releases a host that could reach a server's RPC port could obtain that token unless RPC TLS with `verify_server_hostname` was in force and `rpc_upgrade_mode` was off. Garbage collection, including the rekeying of variables, now runs on the leader only. `Eval.Create`, `Eval.Update` and `Eval.Reblock` discard a token supplied by the caller. The exposure is closed once every server in the region runs this release. [[GH-360](https://github.com/open-wander/wander/pull/360)]
* ui: Files written by tasks are downloaded as `application/octet-stream` with `nosniff` and a sandbox policy, and the download and image preview routes refuse requests made by htmx or as a script, style, frame or worker. API error responses and `/v1/client/fs/stream` carry an explicit content type with `nosniff`. [[GH-369](https://github.com/open-wander/wander/pull/369)]
* ui: Job, allocation, volume, node and server identifiers are escaped wherever the web UI places them in a URL, a response header or the exec WebSocket address, and are checked before the UI builds an API path from them. In earlier releases an identifier chosen by a job author could change the request another user's browser made. [[GH-369](https://github.com/open-wander/wander/pull/369)]
* ui: Log, file and monitor streams release their connection to the agent when the browser disconnects. Writes to an exec WebSocket are serialised; concurrent output on stdout and stderr could stop the agent serving the UI. The `api` package's `Logs`, `Stream` and `Monitor` stop when the caller cancels. [[GH-369](https://github.com/open-wander/wander/pull/369)]
* ui: The allocation logs tab and log stream check the read-logs capability. Before, a token that could read a job but not its logs could open the log viewer, although the API still refused the log data. [[GH-311](https://github.com/open-wander/wander/pull/311)]

IMPROVEMENTS:

* agent: A reload logs a warning for each of `tls.verify_server_hostname`, `tls.verify_https_client`, `tls.tls_min_version` and `tls.tls_cipher_suites` whose configured value is not in effect, because these options need an agent restart. [[GH-330](https://github.com/open-wander/wander/pull/330)]
* agent: Shutdown after a signal is bounded by the new `shutdown_timeout` option (default 60s). When it expires, the agent logs an error, writes a goroutine dump to stderr and exits with a non-zero status instead of waiting for the service manager to kill it. [[GH-314](https://github.com/open-wander/wander/pull/314)]
* agent: The agent logs a warning at start-up when an `audit` block is configured. The block has no effect: no audit events are written to its sinks. [[GH-333](https://github.com/open-wander/wander/pull/333)]
* agent: The agent sends systemd readiness, reload and stop notifications when NOTIFY_SOCKET is set, so units with `Type=notify` or `Type=notify-reload`, such as those from Nomad 2.x packages, work without changes [[GH-300](https://github.com/open-wander/wander/pull/300)]
* cli: Help text, examples and messages name the `wander` command instead of `nomad`. [[GH-261](https://github.com/open-wander/wander/pull/261)]
* cli: Job files with fields Wander does not know now register with a warning naming each field, instead of failing to parse. JSON jobs submitted to the HTTP API get the same warnings. The agent option `reject_unknown_job_fields` refuses such jobs with 400 instead [[GH-286](https://github.com/open-wander/wander/pull/286)]
* cli: `operator raft logs` prints `REDACTED` in place of ACL token secrets, node secrets, leader tokens, CSI secrets, variable items and job submission sources. Stored data is not changed. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* client: A secrets plugin's error has secret values redacted and is cut to 256 bytes, its standard error is discarded, and after a client restart a plugin failure leaves the running task running and is retried. [[GH-328](https://github.com/open-wander/wander/pull/328)]
* client: Templates accept `once`, which renders the template when the task starts and never again, and change scripts accept `run_on_first_render`, which also runs the script once the task has started [[GH-363](https://github.com/open-wander/wander/pull/363)]
* client: The agent logs a warning at start-up when both the current and the legacy name of a client option are set (for example `driver.denylist` and `driver.blacklist`). The current name is used and the legacy one is ignored. [[GH-333](https://github.com/open-wander/wander/pull/333)]
* client: The first failure in a run of retried Vault or OpenBao logins emits a task event, so a task left pending by a broken auth method shows in `alloc status`. [[GH-258](https://github.com/open-wander/wander/pull/258)]
* config: The agent accepts and ignores the `sentinel` block that Nomad 1.6.5 configurations may carry, and logs a warning at start when a configuration sets it. Earlier versions stored its settings without using them. [[GH-235](https://github.com/open-wander/wander/pull/235)]
* config: The agent option `http_api_cors_allowed_origins` lists the origins whose browser requests may change state through the HTTP API. When it is set, only those origins receive CORS headers on the routes that send them; when it is unset, every origin may read those routes, as before. `"*"` turns the check off and logs a warning at start-up. [[GH-337](https://github.com/open-wander/wander/pull/337)]
* config: Three optional settings, off unless set: `telemetry { require_token_for_metrics = true }` makes `/v1/metrics` require a token with `agent:read`; `client { host_volume_register_allowed_paths }` limits the host paths a registered volume may use; and `http_api_cors_allowed_origins`, when set, now also limits which origins receive CORS headers. An agent older than this release refuses to start when its configuration contains either of the first two keys, so remove them before a rollback. [[GH-369](https://github.com/open-wander/wander/pull/369)]
* consul: Services accept `kind`, the Consul service kind to register them as, for a gateway the job runs itself [[GH-370](https://github.com/open-wander/wander/pull/370)]
* consul: When Consul refuses a service registration, the task gets an event naming the service, and the client goes on registering the allocation's other services. [[GH-258](https://github.com/open-wander/wander/pull/258)]
* deps: Update `hashicorp/hcl/v2` to `v2.26.0` through the `open-wander/hcl` fork, which carries the patches the job file parser needs [[GH-338](https://github.com/open-wander/wander/pull/338)]
* docker: Tasks accept the `cgroupns` option, which sets the container's cgroup namespace mode to `host` or `private` [[GH-362](https://github.com/open-wander/wander/pull/362)]
* drivers: The `exec`, `raw_exec` and `java` drivers no longer log a task's arguments when it starts. [[GH-315](https://github.com/open-wander/wander/pull/315)]
* jobspec: Variable types accept `optional()` object attributes with defaults, and the `any` type. Values given with `-var` or `NOMAD_VAR_` for an `any` variable are read as expressions, so strings need quotes [[GH-339](https://github.com/open-wander/wander/pull/339)]
* migrate: `migrate push` errors also redact the escaped forms of a secret, such as its JSON-escaped text. [[GH-315](https://github.com/open-wander/wander/pull/315)]
* server: A Raft connection refused because the peer certificate does not carry the server name of the region is logged as a warning. [[GH-330](https://github.com/open-wander/wander/pull/330)]
* server: A server with ACLs enabled logs a warning at start-up when servers are not verified by certificate (`tls.rpc` and `tls.verify_server_hostname` on, `tls.rpc_upgrade_mode` off), and a further line when no gossip encryption key is set. The operations runbook has a new section "Protect the server ports". [[GH-334](https://github.com/open-wander/wander/pull/334)]
* server: Every job version gate refuses with HTTP 503 and `<feature> refused: all servers in region "<region>" must be running Wander <version> or later` on job register, revert, plan, scale and dispatch, and job validate reports it as a validation error. The workload identity gates answered with HTTP 500, and the sticky volume and job `ui` gates were checked on register only, with different texts. [[GH-305](https://github.com/open-wander/wander/pull/305)]
* server: Reschedule policies accept a `delay` and `max_delay` down to 1s. A policy with unlimited attempts and a delay under 5s gets a job warning [[GH-355](https://github.com/open-wander/wander/pull/355)]
* ui: /ui/optimize redirects to the jobs list, as Nomad 1.6.5 does. [[GH-317](https://github.com/open-wander/wander/pull/317)]
* ui: Job and task-group pages offer Exec into a running task when the token has the alloc-exec capability [[GH-278](https://github.com/open-wander/wander/pull/278)]
* ui: Long service tags, deployment progress, allocation service addresses and long file names no longer overflow or clip, the search box shows one clear button, and the in-page error panel has padding. [[GH-322](https://github.com/open-wander/wander/pull/322)]
* ui: Nomad 1.6.5 UI links to `/ui/csi`, `/ui/jobs/{id}@{namespace}/{group}`, `/ui/jobs/{id}@{namespace}/dispatch`, `/ui/variables/var/*` and `/ui/variables/path/*` redirect to the matching Wander pages. [[GH-275](https://github.com/open-wander/wander/pull/275)]
* ui: Periodic and parameterized jobs list their child jobs in a Job Launches section, and a child job links to its parent [[GH-277](https://github.com/open-wander/wander/pull/277)]
* ui: Task URLs under an allocation are served, the logs URL selects the task named in the path, and each task shows its volume mounts [[GH-281](https://github.com/open-wander/wander/pull/281)]
* ui: The Clients list and client detail page show the Wander version each client runs, from a new `wander.version` node attribute, in place of the Nomad API compatibility version. The client detail page shows the compatibility version separately [[GH-301](https://github.com/open-wander/wander/pull/301)]
* ui: The agent logs a warning at start-up when `tls.http` is enabled and the web UI's own requests to the advertised HTTP address would fail: no client certificate in the environment while `tls.verify_https_client` is set, or an agent certificate that the UI's client does not trust. The UI reads its TLS settings from the `WANDER_*` environment variables, not from the `tls` block. [[GH-333](https://github.com/open-wander/wander/pull/333)]
* ui: The allocation page shows CPU and memory usage charts for the time the page has been open, for up to the last hour. [[GH-262](https://github.com/open-wander/wander/pull/262)]
* ui: The allocation page shows the latest status, output and time of each Nomad service health check, grouped by service. [[GH-274](https://github.com/open-wander/wander/pull/274)]
* ui: The client page charts host CPU and memory usage over the last hour, sampled while the page is open [[GH-280](https://github.com/open-wander/wander/pull/280)]
* ui: The deployment page lists the health changes of the deployment's allocations, newest first. The job and task group pages show each group's update settings. The job page links to the job's active deployment, where it can be promoted or failed. [[GH-306](https://github.com/open-wander/wander/pull/306)]
* ui: The dynamic host volume page shows created and modified times in the server's local time, like the other pages. [[GH-324](https://github.com/open-wander/wander/pull/324)]
* ui: The services list, service detail page and job Services tab show the health-check status of each service registration, as the allocation page does. [[GH-319](https://github.com/open-wander/wander/pull/319)]

DEPRECATIONS:

* The Nomad API compatibility version (the `nomad.version` client attribute, the `build` server tag and the `Version` field of `/v1/nodes`) is deprecated as a display value. It stays at 1.6.5 for inherited version gates, job constraints and API clients. The Wander release is in `wander.version`, `wander_version` and `WanderVersion`. [[GH-304](https://github.com/open-wander/wander/pull/304)]
* acl: The namespace capability `sentinel-override` is renamed `policy-override`. Policies that use the old name keep working, and the server logs a deprecation warning when one is written. A policy that uses `policy-override` is refused until every server in every region runs Wander 0.3.0 or later. [[GH-235](https://github.com/open-wander/wander/pull/235)]

BUG FIXES:

* agent: The request method in the warning logged for a refused cross-site request is truncated at 256 bytes. [[GH-354](https://github.com/open-wander/wander/pull/354)]
* agent: `OPTIONS *` goes through the `http_allowed_hosts` check when the list is set. [[GH-372](https://github.com/open-wander/wander/pull/372)]
* api: A list filter that the filter library cannot evaluate, such as `is empty` on a structure, returns a 400 naming the filter instead of a 500. [[GH-372](https://github.com/open-wander/wander/pull/372)]
* api: `Nodes().GC`, `Nodes().GcAlloc` and `Allocations().GC` return nil on success. They returned `EOF` because the empty response was decoded. They now use `PUT`. [[GH-337](https://github.com/open-wander/wander/pull/337)]
* client: A client `template` block that sets only `wait_bounds` is now applied. A later configuration file that sets only `wait_bounds` changes the bounds and keeps the other template settings of earlier files; a later block with other settings and no `wait_bounds` still replaces the earlier block, including its bounds. [[GH-329](https://github.com/open-wander/wander/pull/329)]
* client: Invalid `wait_bounds` (minimum above maximum) are ignored with a warning in the agent log instead of failing every task that has a template. [[GH-329](https://github.com/open-wander/wander/pull/329)]
* consul: A service that cannot be deregistered no longer stops the synchronisation of the others. A sidecar proxy entry whose parent service is gone is deregistered. [[GH-369](https://github.com/open-wander/wander/pull/369)]
* jobspec: A job file that uses an unset variable with no type inside a `for` expression returns an error instead of crashing the parser. [[GH-372](https://github.com/open-wander/wander/pull/372)]
* keyring: A variable re-encryption that runs out of time after a key rotation continues in a follow-up evaluation. In earlier releases the follow-up was refused and the remaining variables waited for the next periodic run. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* server: A TLS reload no longer races with connections being accepted. If the RPC listener cannot be bound again, the reload tries five times, and the next reload binds it again whichever configuration it brings. In earlier releases the server stayed without an RPC listener until it was restarted. [[GH-372](https://github.com/open-wander/wander/pull/372)]
* server: A panic in a streaming RPC handler is recovered and logged, and no longer stops the server. A request to a client node that has no open session returns an error. [[GH-368](https://github.com/open-wander/wander/pull/368)]
* server: Fixed a server that could not stop cleanly after a follower rejected replicated entries or reported a newer term. A deadlock in pipelined Raft replication left a goroutine that Raft shutdown waited for, so the stop ran into `shutdown_timeout` or the service manager's limit. Servers now replicate without pipelining. [[GH-361](https://github.com/open-wander/wander/pull/361)]
* server: Stopping a server closes its in-flight Raft connections, so a peer that accepts a connection but never answers can no longer hold up shutdown. The TLS handshake on outgoing Raft connections is now bounded by the dial timeout. [[GH-313](https://github.com/open-wander/wander/pull/313)]
* server: Stopping a server no longer waits on the background Consul service identity token revocation. Before, shutdown could block indefinitely when a revocation pass was in progress or waiting for the same lock. [[GH-313](https://github.com/open-wander/wander/pull/313)]
* server: The node drainer's loop stops when leadership is established again. In earlier releases the old loop kept running beside the new one. [[GH-372](https://github.com/open-wander/wander/pull/372)]
* ui: A link inside a clickable table row opens only its own page; the row's page was also requested and could replace it [[GH-302](https://github.com/open-wander/wander/pull/302)]
* ui: Choosing a task or pressing Refresh on an allocation's Files tab replaces the whole tab, so it no longer shows a second header, and Refresh uses the chosen task. [[GH-309](https://github.com/open-wander/wander/pull/309)]
* ui: Compact tables on the Clients, Jobs and Allocations lists now use compact cell padding, so the Clients table fits the page from 1280 pixels wide and the resource labels no longer run into their values [[GH-301](https://github.com/open-wander/wander/pull/301)]
* ui: Following a link to a page that is not found, forbidden or unavailable shows the error page and updates the breadcrumbs, tab title, sidebar and address bar. [[GH-309](https://github.com/open-wander/wander/pull/309)]
* ui: Global search allocation results now link to the allocation by its ID instead of its name, which returned an error page. [[GH-316](https://github.com/open-wander/wander/pull/316)]
* ui: Going Back after reloading a not-found, forbidden or cluster-unavailable page now shows the previous page instead of leaving the error on screen. [[GH-321](https://github.com/open-wander/wander/pull/321)]
* ui: Job, allocation and client links in service registration tables now keep the namespace and region of the registration. [[GH-324](https://github.com/open-wander/wander/pull/324)]
* ui: Moving between pages now updates the breadcrumbs, the page title and the highlighted sidebar item, which kept showing the previous page until a reload [[GH-302](https://github.com/open-wander/wander/pull/302)]
* ui: Pages that check permissions show the cluster-unavailable page when the cluster cannot check the ACL token or read its policies. They previously showed 403 Forbidden. [[GH-336](https://github.com/open-wander/wander/pull/336)]
* ui: Periodic and parameterized parent jobs show the counts of their child jobs on the Jobs list, in place of an allocation count that is always zero [[GH-302](https://github.com/open-wander/wander/pull/302)]
* ui: Reverting a job to an earlier version from the Versions tab works again; the confirmation dialog did not open [[GH-302](https://github.com/open-wander/wander/pull/302)]
* ui: Task start and finish times and file modification times on the allocation and task pages use the same local time as the rest of the page. Before, they showed UTC, so events could appear out of order. [[GH-318](https://github.com/open-wander/wander/pull/318)]
* ui: The Jobs and Allocations tables fit a 1440 px window with long job names. Long names are cut with an ellipsis and shown in full on hover. [[GH-309](https://github.com/open-wander/wander/pull/309)]
* ui: The Submit button in the job plan dialog and the Cancel button when deleting a variable work again [[GH-302](https://github.com/open-wander/wander/pull/302)]
* ui: The access control pages show that ACLs are disabled when they are, instead of asking for a management token. [[GH-317](https://github.com/open-wander/wander/pull/317)]
* ui: The allocation Files tab no longer stays on "Loading..." after the Exec tab has been open [[GH-302](https://github.com/open-wander/wander/pull/302)]
* ui: The exec tab encodes the task and command from the URL as JavaScript strings, so a quote in either no longer breaks the terminal [[GH-282](https://github.com/open-wander/wander/pull/282)]
* ui: The file preview no longer loops on an HCL file that contains a negative number. Saving an ACL policy with empty rules is refused with a message, and the stored job association of a policy is kept on edit. An address of the form `/ui/jobs/<id>@<namespace>` is no longer split when the job ID itself contains `@`. [[GH-369](https://github.com/open-wander/wander/pull/369)]
* ui: The log viewer's line count now counts displayed lines rather than received stream frames. [[GH-322](https://github.com/open-wander/wander/pull/322)]
* ui: The topology version filter, the servers list and the client and server detail pages show the Wander version of each node, or unknown when a node does not report one, and no longer show the Nomad API compatibility version beside it [[GH-303](https://github.com/open-wander/wander/pull/303)]
* ui: Unknown `/ui/` paths and missing servers, variables, allocations and task groups now show the styled not-found page instead of a plain 404 or 502 response. A malformed or short allocation ID is reported as not found. [[GH-320](https://github.com/open-wander/wander/pull/320)]
* ui: Wander versions in the Clients, Servers and Topology views sort in version order, with unknown versions last. [[GH-309](https://github.com/open-wander/wander/pull/309)]

NOTES:

* client: In a task with both an `artifact` and a `vault` block, artifacts now download after the Vault login. [[GH-315](https://github.com/open-wander/wander/pull/315)]
* consul: Jobs with Consul identities are refused until every server in the region runs this release. Upgrade servers first, then clients: a client from an earlier release ignores Consul identities and registers services with its own Consul token. When servers set `consul.task_identity`, submit jobs with a CLI from this release; earlier CLIs send an empty `consul` block in every group, which gives every task a Consul login. [[GH-258](https://github.com/open-wander/wander/pull/258)]
* event stream: A wildcard namespace subscription ends when its ACL token expires or is deleted. An ACL policy that names a variables namespace with a glob, such as `team-*`, is now accepted by variable search. [[GH-366](https://github.com/open-wander/wander/pull/366)]
* jobspec: Jobs with secrets are refused until every server in the region runs this release. [[GH-305](https://github.com/open-wander/wander/pull/305)]
* server: A job with a reschedule `delay` or `max_delay` under 5s can only be registered or reverted once the leader runs this release. During a rolling upgrade, or after a rollback to an earlier release, an older leader refuses `job run` and `job revert` for such a job with `Delay cannot be less than 5s`. Jobs already stored keep running and rescheduling. [[GH-355](https://github.com/open-wander/wander/pull/355)]
* server: A reschedule `delay` of exactly 1s gives no wait: the replacement allocation is placed in the same evaluation as the failure. A delay above 1s is honoured. With unlimited attempts, a constant 1s delay and a restart policy of `attempts = 0`, a task that fails on start is replaced about once a second. [[GH-355](https://github.com/open-wander/wander/pull/355)]
* server: A server that loses leadership while a node's heartbeat expires can no longer hand that status change to the new leader. The new leader marks the node down when its own timer for the node expires, which can be up to the failover heartbeat period later. [[GH-371](https://github.com/open-wander/wander/pull/371)]
* server: Garbage collection uses the leader's thresholds, such as `job_gc_threshold` and `node_gc_threshold`; the values set on followers no longer apply. A leader with `num_schedulers = 0` runs garbage collection itself. [[GH-360](https://github.com/open-wander/wander/pull/360)]
* server: Jobs that set a service's `kind` are refused until every server in the region runs this release. [[GH-370](https://github.com/open-wander/wander/pull/370)]
* server: Jobs that set a template's `once` or a change script's `run_on_first_render` are refused until every server in the region runs this release. [[GH-363](https://github.com/open-wander/wander/pull/363)]
* server: Raft logs written by earlier releases keep the credentials they recorded until the log is compacted into a snapshot, and backups of the data directory keep them for as long as the backups exist. A server on an earlier release that holds leadership during a rolling upgrade still records them. Protect the data directory and its backups, and consider rotating ACL tokens after every server is upgraded. [[GH-364](https://github.com/open-wander/wander/pull/364)]
* ui: The htmx history cache is off, so Back reloads the page from the server. A dev agent that listens beyond loopback logs a warning at start. [[GH-369](https://github.com/open-wander/wander/pull/369)]

## 0.2.3 (December 16, 2026)

IMPROVEMENTS:

* docker: The Docker driver runs when the client agent is not root on a Linux host with cgroups v2. Earlier versions reported the driver as undetected with "Driver must run as root", so Docker jobs stayed pending. Without root the driver leaves container cgroups to Docker and refuses tasks that reserve CPU cores, and the agent logs a warning at startup. [[GH-251](https://github.com/open-wander/wander/pull/251)]

## 0.2.2 (December 15, 2026)

FEATURES:

* jobspec: Job files accept a `ui` block with a description and links, which the web UI shows on the job page. The description is rendered as GitHub Flavored Markdown with raw HTML removed. A job with a `ui` block is refused until every server runs 0.2.2 or later. [[GH-245](https://github.com/open-wander/wander/pull/245)]

IMPROVEMENTS:

* build: The macOS binaries are signed with a Developer ID and notarised by Apple. [[GH-243](https://github.com/open-wander/wander/pull/243)]

## 0.2.1 (December 14, 2026)

BUG FIXES:

* build: The `ghcr.io/open-wander/wander` version and `latest` tags point at an image index with both linux/amd64 and linux/arm64. Earlier releases pushed each architecture to the same tags, so a tag held only the architecture whose build finished last. [[GH-234](https://github.com/open-wander/wander/pull/234)]

## 0.2.0 (December 13, 2026)

FEATURES:

* vault: Tasks can log in to Vault or OpenBao with a `vault_default` workload identity through JWT auth, so servers need no Vault token for them. The job `vault` block gains `role`, `cluster` and `allow_token_expiration`, and the agent `vault` block gains `default_identity` and `jwt_auth_backend_path`. See `docs/operations/workload-identity.md`. [[GH-193](https://github.com/open-wander/wander/pull/193)]

BREAKING CHANGES:

* acl: Job plan and job validate check the host volume and CSI volume mount capabilities that job register checks, and refuse a token without them with `Permission denied`. A token that may submit or read jobs but not mount a volume the job requests can no longer plan or validate that job. [[GH-139](https://github.com/open-wander/wander/pull/139)]

SECURITY:

* build: Build with Go 1.27.5 and golang.org/x/net v0.64.0, which fix GO-2026-7037, GO-2026-7038, GO-2026-7039, GO-2026-7049, GO-2026-7051 and GO-2026-7052. Wander no longer depends on github.com/moby/moby/v2, which GO-2026-7067 affects. [[GH-212](https://github.com/open-wander/wander/pull/212)]
* client: Refuse files in a task's `secrets/` and `private/` directories when they are reached through a symlink, and refuse listing, statting and watching those directories through the file system endpoints. Earlier versions allowed a user with `read-fs` to read a secret file through a symlink the task created. [[GH-225](https://github.com/open-wander/wander/pull/225)]
* server: Limit the scheduler worker pool to 1024 workers in the agent API, on reload and in the agent configuration. Earlier versions accepted any number, so a token with `agent:write` could exhaust a server's memory. [[GH-227](https://github.com/open-wander/wander/pull/227)]
* ui: Escape the request path, namespace and other request data on the not found, forbidden and cluster unavailable pages. Earlier versions put them into the page unescaped, so a crafted link could add markup to an error page. [[GH-226](https://github.com/open-wander/wander/pull/226)]
* ui: Refuse POST, PUT and DELETE requests to the web UI that a browser marks as cross-site, or that carry an Origin naming another host without the htmx request header. The host volume pages already applied this rule; it now applies to every UI write route, with or without ACLs. [[GH-140](https://github.com/open-wander/wander/pull/140)]

IMPROVEMENTS:

* agent: The HTTP API closes a connection that has not finished sending its request headers within 30 seconds, or within `https_handshake_timeout` when TLS is enabled and that timeout is shorter. With TLS enabled, a TLS handshake is also limited to 30 seconds, so an `https_handshake_timeout` above 30 seconds no longer extends it. [[GH-145](https://github.com/open-wander/wander/pull/145)]
* api: The websocket client now reads at most 64 KiB of the response body when a handshake fails. [[GH-145](https://github.com/open-wander/wander/pull/145)]
* cli: `wander volume status` takes `-node` and `-node-pool` to filter the dynamic host volume list. [[GH-176](https://github.com/open-wander/wander/pull/176)]
* client: A Vault token from a workload identity login that cannot be renewed, such as a batch token, is replaced by a new login once 70 to 73 percent of its TTL has passed, instead of about half, so the task's `change_mode` fires less often. The point within that range is random, so tasks started together do not log in together. [[GH-203](https://github.com/open-wander/wander/pull/203)]
* client: A Vault token renewal waiting on a slow Vault no longer delays the renewal of other tasks' tokens, and stopping the client ends renewals still in progress. Vault logins and token lookups no longer rebuild the Vault client and read the `VAULT_*` environment again for each request. [[GH-202](https://github.com/open-wander/wander/pull/202)]
* client: When the workload identity token file cannot be given to the task user, write it with mode 0644 instead of 0666, so only its owner can change it. [[GH-146](https://github.com/open-wander/wander/pull/146)]
* client: Write the client ID and secret ID files in the client state directory with mode 0600 instead of 0700. [[GH-144](https://github.com/open-wander/wander/pull/144)]
* deps: Update `moby/moby/v2` to v2.0.0-beta.14 and `docker/cli` to v29.2.1, which fixes GO-2026-5746, GO-2026-5668, GO-2026-5617 and GO-2026-4610. The Docker driver no longer reads an email from a Docker config file. [[GH-152](https://github.com/open-wander/wander/pull/152)]
* host volumes: The error for an unsupported attachment or access mode names the mode field and the requested value. [[GH-175](https://github.com/open-wander/wander/pull/175)]
* ui: The sidebar shows the Wander icon, and every page, including the error pages, has it as its favicon. [[GH-206](https://github.com/open-wander/wander/pull/206)]

DEPRECATIONS:

* vault: The token workflow, in which servers derive task tokens from the job's `policies` with their own Vault token, is deprecated in favour of logging in with workload identities. It keeps working alongside the login. [[GH-193](https://github.com/open-wander/wander/pull/193)]

BUG FIXES:

* agent: The 400 response for an invalid stale query parameter is now sent as text/plain with X-Content-Type-Options set to nosniff. [[GH-145](https://github.com/open-wander/wander/pull/145)]
* api: The client the `api` package makes for talking to a single node keeps every setting of the caller's HTTP transport, and no longer shares or changes the caller's TLS settings. [[GH-197](https://github.com/open-wander/wander/pull/197)]
* cli: `wander volume delete -type host` and `volume deregister -type host` work with a token that has only `host-volume-delete`. The full volume ID is then required. [[GH-167](https://github.com/open-wander/wander/pull/167)]
* client: A configuration reload (SIGHUP) rescans the host volume plugin directory at once instead of waiting for the next periodic pass. [[GH-173](https://github.com/open-wander/wander/pull/173)]
* client: After a client restart, a running task in the token workflow whose recovered Vault token can no longer be renewed, such as after the client was down for longer than the token's TTL, gets a new token and its `change_mode`, which restarts it by default. Earlier versions wrote the new token without applying `change_mode`, so a task that read its token at start kept the expired one. [[GH-193](https://github.com/open-wander/wander/pull/193)]
* client: Browsing an allocation's files blocks a task's `secrets` and `private` directories by exact directory name, so a sibling such as `secrets-old` can be read, and on macOS a differently cased path such as `SECRETS/vault_token` is refused. [[GH-197](https://github.com/open-wander/wander/pull/197)]
* client: Fixed a bug where `alloc exec` into a task that kept running across a client agent restart failed with "plugin is shut down" and ended the task. The executor logged through a pipe to the agent that started it, and its first write after that agent exited ended the executor. The executor now logs to its own log file. Tasks started by an earlier build keep their old executor until they restart. [[GH-142](https://github.com/open-wander/wander/pull/142)]
* client: Host volume plugin error text redacts parameter values also when the plugin echoes them JSON-escaped or Go-quoted. [[GH-170](https://github.com/open-wander/wander/pull/170)]
* client: Wait before deriving a new Vault token when renewal of a freshly derived one cannot start, emit a task event each time, and fail the task after five tokens in a row. Earlier versions derived again at once, in a loop. [[GH-193](https://github.com/open-wander/wander/pull/193)]
* client: Write `secrets/vault_token` with mode 0644. Earlier versions made it writable by every user. [[GH-193](https://github.com/open-wander/wander/pull/193)]
* client: Treat a negative `reserved.disk` and a negative `cpu_total_compute` as zero instead of wrapping to a very large value. [[GH-144](https://github.com/open-wander/wander/pull/144)]
* server: A host volume that the client reports as unavailable when it is created or registered is stored as `unavailable`, or `ready` when its node already advertises it, instead of always `ready`. This takes effect once every server runs this version. [[GH-172](https://github.com/open-wander/wander/pull/172)]
* server: A job with a `sticky = true` host volume request is refused with 503 while any server of the region runs a Wander version older than 0.1.2. An older server dropped the field and its job state differed from the leader's. [[GH-169](https://github.com/open-wander/wander/pull/169)]
* server: Job admission validators check the job the mutators returned. Earlier versions validated the job as submitted, so a mutator that returned a new job instead of changing it in place had its changes stored without validation. None of the built-in mutators do this. [[GH-199](https://github.com/open-wander/wander/pull/199)]
* storage: Answer an orphan list or orphan removal that names a 36-character node ID that is not a UUID with an empty list or 404 instead of a server error. [[GH-137](https://github.com/open-wander/wander/pull/137)]
* ui: Actions are shown according to the same namespace rule resolution as the server: an exact rule or a deny is no longer overridden by a broader glob rule. [[GH-174](https://github.com/open-wander/wander/pull/174)]

NOTES:

* config: `tls_prefer_server_cipher_suites` is accepted but has no effect, because Go has ignored the setting since 1.17. The agent logs a warning at start when a config sets it. [[GH-197](https://github.com/open-wander/wander/pull/197)]

## 0.1.5 (December 03, 2026)

BUG FIXES:

* client: Refuse to register a host volume path that lies inside another volume's directory or is `host_volumes_dir` itself, and refuse to delete a volume while a registered volume lies inside its directory. Versions 0.1.2 to 0.1.4 removed the registered data when the other volume was deleted. [[GH-163](https://github.com/open-wander/wander/pull/163)]
* server: The plan applier counts a `single-node-single-writer` host volume allocation that the server stopped but that still runs on its client. Versions 0.1.2 to 0.1.4 could place a second writer next to it when the scheduler worked from an older snapshot. [[GH-164](https://github.com/open-wander/wander/pull/164)]

## 0.1.4 (December 03, 2026)

SECURITY:

* server: Refuse an authentication token whose key ID header is not a string. With ACLs enabled, versions up to 0.1.3 stopped the server process when such a token reached it over RPC, including requests forwarded by a client agent. See [GHSA-4gq7-wp5h-hv75](https://github.com/open-wander/wander/security/advisories/GHSA-4gq7-wp5h-hv75). [[GH-156](https://github.com/open-wander/wander/pull/156)]

## 0.1.3 (December 02, 2026)

SECURITY:

* client: Unpack a migrated allocation directory only inside the destination directory. Versions up to 0.1.2 followed `../` entry names and symlinks in the stream from the previous client node. See [GHSA-28f6-56rw-9g28](https://github.com/open-wander/wander/security/advisories/GHSA-28f6-56rw-9g28). [[GH-147](https://github.com/open-wander/wander/pull/147)]
* drivers/docker: Refuse a `load` archive path or symlink that leads outside the task's `local` directory. Versions up to 0.1.2 opened the file it named on the host. See [GHSA-4qgx-ffcx-fjgr](https://github.com/open-wander/wander/security/advisories/GHSA-4qgx-ffcx-fjgr). [[GH-148](https://github.com/open-wander/wander/pull/148)]

## 0.1.2 (December 01, 2026)

FEATURES:

* storage: Add dynamic host volumes. A dynamic host volume is a directory on one client that the servers record, place, mount in tasks and remove. The operator guide is `docs/operations/dynamic-host-volumes.md`. [[GH-59](https://github.com/open-wander/wander/pull/59)]

BREAKING CHANGES:

* periodic: A periodic job whose cron spec has a day-of-week of `6-7` or `sat-sun` launched only on Saturdays and now also launches on Sundays. Check jobs that use `0-0`, `7-7` or a day with a leading zero such as `05` before upgrading. [[GH-92](https://github.com/open-wander/wander/pull/92)]

SECURITY:

* acl: Refuse a client node secret as an ACL token on server endpoints when ACLs are enabled. Versions up to 0.1.1 accepted it. See [GHSA-5pv7-663p-fvqj](https://github.com/open-wander/wander/security/advisories/GHSA-5pv7-663p-fvqj).

IMPROVEMENTS:

* acl: Add the namespace capabilities `host-volume-create`, `host-volume-register`, `host-volume-read`, `host-volume-write` and `host-volume-delete`. The `read` and `write` policy shorthands include them. [[GH-59](https://github.com/open-wander/wander/pull/59)]
* acl: Show a dynamic host volume in a node read only to a token that may read host volumes in the namespaces holding a record with that ID. Static host volumes are shown as before. [[GH-95](https://github.com/open-wander/wander/pull/95)]
* api: Add `Client.HostVolumes()` to the Go client, with list, read, create, register, delete, deregister, claim and orphan methods. [[GH-111](https://github.com/open-wander/wander/pull/111)]
* api: Add `DELETE /v1/volume/host/:id/delete`, `DELETE /v1/volume/host/:id/deregister`, `GET /v1/volumes/claims` and `DELETE /v1/volumes/claim/:claim_id`. [[GH-108](https://github.com/open-wander/wander/pull/108)]
* api: Add `GET /v1/volumes?type=host` and `GET /v1/volume/host/:id` to list and read dynamic host volumes. Both need `host-volume-read`. The list leaves out the host path. [[GH-88](https://github.com/open-wander/wander/pull/88)]
* api: Add `PUT` and `POST` on `/v1/volume/host/create` and `/v1/volume/host/register`. A body with a volume ID updates that volume. `PolicyOverride` is accepted and has no effect. [[GH-100](https://github.com/open-wander/wander/pull/100)]
* build: Build with Go 1.27.4. [[GH-52](https://github.com/open-wander/wander/pull/52)]
* build: Update `hashicorp/go-rootcerts` to v1.1.0. [[GH-53](https://github.com/open-wander/wander/pull/53)]
* cli: Add host volume support to `volume init`, `volume create` and `volume register` with `-type host`, `-detach` and `-verbose`. [[GH-112](https://github.com/open-wander/wander/pull/112)]
* cli: Add host volume support to `volume status`, `volume delete` and `volume deregister` with `-type host`, and add `volume claim list`, `volume claim delete`, `volume orphan list` and `volume orphan delete`. [[GH-114](https://github.com/open-wander/wander/pull/114)]
* client: Add the `host_volumes_dir` and `host_volume_plugin_dir` client configuration keys, the built-in `mkdir` host volume plugin and discovery of external host volume plugins. The keys default to `host_volumes` and `host_volume_plugins` under `data_dir`, and the two directories must differ. [[GH-66](https://github.com/open-wander/wander/pull/66)]
* client: Add the client RPC that creates a dynamic host volume through its plugin. A repeated create with the same fields answers from the client's record and does not run the plugin again. [[GH-96](https://github.com/open-wander/wander/pull/96)]
* client: Add the client RPCs that delete a plugin-created host volume and deregister a registered one. Deregister never touches the directory. [[GH-101](https://github.com/open-wander/wander/pull/101)]
* client: Keep a restored task running when its dynamic host volume is not ready after a client restart. A fresh start or a later restart still fails with the host volume validation error. [[GH-83](https://github.com/open-wander/wander/pull/83)]
* client: Mount dynamic host volumes in tasks from the volumes the node currently advertises. A task waits for the first restore of the client's volumes when a requested source is missing. [[GH-76](https://github.com/open-wander/wander/pull/76)]
* deps: Update the OpenTelemetry modules to v1.47.0 and `gorilla/websocket` to a commit that fixes GO-2026-6278. [[GH-87](https://github.com/open-wander/wander/pull/87)]
* scheduler: Add the `single-node-single-writer` and `single-node-multi-writer` access modes for host volumes. A volume that is single-writer admits several readers or one writer. A read-only request is refused on a `single-node-writer` volume. [[GH-75](https://github.com/open-wander/wander/pull/75)]
* scheduler: Add the `sticky` option of the task group `volume` block. A sticky group keeps its node and dynamic host volume across reschedules through a claim. [[GH-77](https://github.com/open-wander/wander/pull/77)]
* scheduler: Count an allocation that is being preempted as the holder of its dynamic host volume until its client stops it. [[GH-81](https://github.com/open-wander/wander/pull/81)]
* scheduler: Keep the sticky claim of an allocation on a disconnected client, so that the replacement waits for the same volume. [[GH-82](https://github.com/open-wander/wander/pull/82)]
* scheduler: Place a job that mounts a dynamic host volume only on a node whose volume record is in the job namespace, ready and has a matching capability. [[GH-74](https://github.com/open-wander/wander/pull/74)]
* scheduler: Refuse a placement on a dynamic host volume that the node stopped advertising between scheduling and plan apply. [[GH-94](https://github.com/open-wander/wander/pull/94)]
* server: Add the `HostVolume.Create` and `HostVolume.Register` RPCs for dynamic host volumes. [[GH-97](https://github.com/open-wander/wander/pull/97)]
* server: Add the `HostVolume.Delete` and `HostVolume.Deregister` RPCs. A volume that a live allocation uses is refused with 409. `-force` skips the call to a node that is down, disconnected or unknown. [[GH-103](https://github.com/open-wander/wander/pull/103)]
* server: Add the `HostVolume.ListClaims` and `HostVolume.DeleteClaim` RPCs for the sticky claims of dynamic host volumes. [[GH-102](https://github.com/open-wander/wander/pull/102)]
* server: Gossip the Wander version in the `wander_version` serf tag. The `build` tag stays on the Nomad compatibility version. [[GH-90](https://github.com/open-wander/wander/pull/90)]
* server: Retry dynamic host volumes that are left `requested` or `pending`, on the leader, until they are `ready` or `failed`. [[GH-99](https://github.com/open-wander/wander/pull/99)]
* server: Retry the delete of a dynamic host volume on the leader until the node answers, and refuse a create that arrives after a delete. [[GH-106](https://github.com/open-wander/wander/pull/106)]
* server: Write one `volume operation` audit log line for every change to a dynamic host volume or claim. A line holds the actor, namespace, ID, operation and outcome, and no token secret or host path. [[GH-107](https://github.com/open-wander/wander/pull/107)]
* storage: Choose the node for a dynamic host volume create by node pool, constraints and plugin health. A create that no node fits is recorded as failed with a `no_eligible_node` description. [[GH-72](https://github.com/open-wander/wander/pull/72)]
* storage: Delete the sticky claims of a job when the job is purged or garbage collected. A job stop keeps them. [[GH-78](https://github.com/open-wander/wander/pull/78)]
* storage: List and remove orphaned dynamic host volumes with `GET /v1/volumes/host/orphans` and `DELETE /v1/volume/host/orphan/:node_id/:volume_id`. Nothing removes an orphan automatically. [[GH-109](https://github.com/open-wander/wander/pull/109)]
* storage: Mark a ready dynamic host volume unavailable when its node is down, disconnected or deleted, or no longer advertises the volume. It becomes ready again when the node is up and advertises it. [[GH-93](https://github.com/open-wander/wander/pull/93)]
* storage: Pass `DHV_PARAMETERS` to a host volume plugin as `null` when the volume has no parameters. [[GH-73](https://github.com/open-wander/wander/pull/73)]
* storage: Refuse delete and deregister of a dynamic host volume while a task group claim names it, with 409 `volume has a task group claim; delete the claim first`. `-force` does not skip the check, and a removal no longer deletes claims. [[GH-117](https://github.com/open-wander/wander/pull/117)]
* telemetry: Add bounded metrics for dynamic host volumes, such as `nomad.host_volume.operation`, `nomad.host_volume.volumes` and `client.host_volume.plugin.operation`. No label holds a volume name or ID, a host path or error text. [[GH-118](https://github.com/open-wander/wander/pull/118)]
* ui: Add System, Light and Dark theme controls to the web UI.
* ui: Add create, register, edit and delete of dynamic host volumes to the Host Volumes pages. [[GH-115](https://github.com/open-wander/wander/pull/115)]
* ui: Add the Host Volumes list and detail pages. [[GH-113](https://github.com/open-wander/wander/pull/113)]

BUG FIXES:

* api: Fix list pagination that repeated pages and never reached the end of the list. It affected jobs, variables, CSI volumes and node pool jobs listed with `namespace=*`, and evaluations, allocations, deployments and ACL tokens whose create indexes cross a digit boundary. The `NextToken` format is unchanged. [[GH-56](https://github.com/open-wander/wander/pull/56)]
* csi: List only the volumes in namespaces the token can read when `namespace=*` is given. [[GH-89](https://github.com/open-wander/wander/pull/89)]
* periodic: Fix the day-of-week field of a cron spec. A span that ends on Sunday, such as `6-7` or `sat-sun`, now includes Sunday. A span from Sunday to Sunday, such as `0-0` or `7-7`, now means Sunday only instead of every day. A value with a leading zero, such as `05`, now means that day instead of Sunday. [[GH-92](https://github.com/open-wander/wander/pull/92)]
* storage: Allow a dynamic host volume to set a minimum capacity without a maximum. A zero or omitted maximum means no upper bound. [[GH-130](https://github.com/open-wander/wander/pull/130)]
* storage: Refuse a dynamic host volume create that names a node, or a register, with a node ID that is not a well-formed UUID. The reply is 400 `node_not_found`. It was 500 with an internal message. [[GH-130](https://github.com/open-wander/wander/pull/130)]

NOTES:

* api: External users of the `api` module keep `hashicorp/cronexpr` v1.1.2, because a `replace` directive in the module does not apply to them. The fixed day-of-week parsing applies to the Wander binary only. [[GH-92](https://github.com/open-wander/wander/pull/92)]
* build: Building the UI and site stylesheets needs Node 20 or later. Both now use Tailwind CSS 4.3.5. [[GH-54](https://github.com/open-wander/wander/pull/54)]
* storage: Wander writes new Raft records for dynamic host volumes. It does not import or convert Raft state or snapshots from later Nomad versions. [[GH-59](https://github.com/open-wander/wander/pull/59)]
* test: Add Go integration tests that run a 3-server, 3-client cluster with Consul and Vault in Docker. They are in the separate `integration` module and run in CI on amd64 and arm64. [[GH-60](https://github.com/open-wander/wander/pull/60)]
* test: Add `TestUpgrade_Rolling`, which upgrades a 3-server, 3-client cluster from the 0.1.1 release to this build with jobs running. [[GH-120](https://github.com/open-wander/wander/pull/120)]
* test: Run dynamic host volumes end to end in the integration suite on amd64 and arm64. [[GH-119](https://github.com/open-wander/wander/pull/119)]
* upgrade: A Wander 0.1.1 agent rejects `host_volumes_dir` and `host_volume_plugin_dir` as unexpected keys. Upgrade the binary of a client before adding the keys to its configuration. [[GH-66](https://github.com/open-wander/wander/pull/66)]
* upgrade: A Wander server older than 0.1.2 rejects an ACL policy that lists a `host-volume-*` capability. Apply such policies after every server runs 0.1.2. [[GH-59](https://github.com/open-wander/wander/pull/59)]
* upgrade: Dynamic host volume writes are refused with HTTP 503 and `dynamic host volumes need every server to run Wander 0.1.2 or later` until every server of the region runs 0.1.2. Reads are not refused. [[GH-90](https://github.com/open-wander/wander/pull/90)]
* upgrade: Once a dynamic host volume or claim exists, every Raft snapshot holds the snapshot types 29 and 30. A binary older than 0.1.2 refuses such a snapshot with `Unrecognized snapshot type`, which blocks all state, not only the volumes. Delete every volume and claim and take a fresh snapshot before a downgrade. [[GH-59](https://github.com/open-wander/wander/pull/59)]
* upgrade: The dynamic host volume Raft message types are 100 to 105. A server older than 0.1.2 stops with `failed to apply request` when it applies one. [[GH-90](https://github.com/open-wander/wander/pull/90)]

## 0.1.1 (November 08, 2026)

IMPROVEMENTS:

* ui: Add an allocation reservation map to topology clients so CPU and memory reservations can be compared directly with full schedulable node capacity.

BUG FIXES:

* build: Install the pinned Tailwind CLI from the locked UI npm toolchain so release builds do not depend on a separate GitHub release-asset download.
* ui: Refresh aggregate and per-task allocation resource statistics automatically while an allocation is running instead of requiring a full browser refresh.
* docker: Apply configured container MAC addresses to Docker endpoint networking while retaining compatibility with Docker API versions before 1.44.
* scheduler: Prune zero-value blocked-evaluation statistics whose timestamp is exactly at the retention cutoff.
* site: Confine generated-site link validation to the output root when checking internal references.

## 0.1.0 (November 07, 2026)

BREAKING CHANGES:

* distribution: Rename the executable, packages, and visible product identity to Wander. Inherited Nomad 1.6.5 APIs, configuration, state, and environment variables remain compatibility interfaces for the 0.1.0 release.
* ui: Replace the inherited Ember application with the Wander server-rendered UI at the existing `/ui/` path.

FEATURES:

* ui: Add live, scoped cluster views for jobs, allocations, clients, servers, services, deployments, evaluations, CSI resources, namespaces, variables, access control, and topology.
* ui: Restore job submission and planning, stored templates, HCL2 variables, existing-job editing, structured version diffs and reverts, dispatch and purge, periodic launches, bounded task-group scaling, and job-linked runtime history.
* ui: Add allocation file browsing and previews, rotated log streaming with Head/Live/Tail controls, and same-origin WebSocket exec with reconnect and exit-state handling.
* ui: Add client drain, eligibility, and dynamic-metadata controls; client and server log monitors; deployment promotion/failure; variable CRUD; and ACL policy, token, and role management.
* ui: Restore configured OIDC browser sign-in, scoped global search, inherited keyboard shortcuts, responsive layouts, and keyboard and screen-reader semantics for complex controls.

SECURITY:

* ui: Isolate namespace and region selection per request and browser so one user's selection cannot redirect another user's reads or mutations.
* ui: Populate the variable creation namespace selector from the live cluster and preserve namespace scope after creation.
* ui: Preserve explicit namespace and region scope through links, HTMX requests, mutations, fetches, log streams, and exec sessions.
* ui: Use Wander-owned, HTTP-only browser cookies; require secure cookies for HTTPS and trusted forwarded HTTPS requests; enforce same-origin WebSocket and browser mutation boundaries; and sanitize backend failures before rendering them.
* ui: Enforce anonymous, namespace-restricted client-token, and management-token capabilities across reads, mutations, monitors, logs, files, and exec.
* core: Harden archive and allocation-file reads against path and symlink races, validate numeric conversions at API boundaries, and update vulnerable dependencies so `govulncheck` reports no reachable vulnerabilities.

IMPROVEMENTS:

* build: Embed the Wander UI in release binaries by default and verify the UI build tag in every release archive.
* build: Produce checksummed cross-platform archives, native packages, containers, SBOMs, provenance attestations, and third-party notices from pinned release tooling.
* ui: Preserve the inherited default enablement, `ui { enabled = false }` configuration, root redirect, and content-security-policy behavior.
* ui: Vendor CSP-compatible Alpine assets and prohibit evaluated HTMX expressions and inline scripts.
* ui: Keep Node.js and npm as build/test dependencies only; production requires only the Wander binary.
* ui: Distinguish successful empty results from forbidden, missing, degraded, and unavailable cluster states instead of fabricating data.
* ui: Let allocation logs grow from five visible lines to a viewport-sized maximum, and size terminal, file, and code-editor workspaces consistently from the available viewport.
* ui: Place global search below the breadcrumb row so long allocation paths cannot overlap it.
* ui: Add a persistent version footer that remains outside the scrollable page content.
* ui: Make the footer span the viewport and show the application version in one place.
* compatibility: Retain inherited `NOMAD_*` environment variables, `/v1/...` APIs, protocol headers, configuration, job syntax, plugin identifiers, state, ports, and scheduler fingerprints while adding isolated Wander-owned aliases and browser state.
* docs: Add a 0.1.0 operator runbook covering installation, configuration, Nomad 1.6.5 migration, backup, restore, upgrade, rollback, limitations, and troubleshooting.

BUG FIXES:

* ui: Render live job definitions and ACL policy rules without CSP-restricted Alpine expressions, restore editor contrast, and report the header's API connection state accurately.
* ui: Follow combined allocation stdout and stderr logs without reconnect loops, and keep the log viewer clear of the page edge.
* ui: Switch job definitions between real HCL and JSON content, and restore allocation directory expansion and file previews.
* ui: Restore task-group scale-dialog state and dismissal under the content security policy.
* ui: Show active allocation reservations and schedulable capacity on client and topology views instead of reserved-system resources or fabricated host load.
* ui: Keep deeply expanded allocation file trees scrollable within the workspace while preserving access to file previews and the page footer.
* ui: Stop allocation-log SSE heartbeats cleanly without racing concurrent stream writes.
* ui: Render namespace and region selection success toasts without Alpine expression errors.
* ui: Preserve job source and variables through edit/plan/run workflows, keep lifecycle dialogs open on failed mutations, and retain namespace and region scope through dispatch, purge, scaling, deployment, and evaluation actions.
* ui: Report live client and allocation resource data, service registrations, placement failures, and partial API failures truthfully instead of displaying fabricated zeros or empty states.
* core: Prevent plan application from mutating a shared state-snapshot job while retaining the inherited allocation-update contract.
* debug: Wait for event, monitor, and profile capture workers before archiving operator-debug output, and stop signal watchers when capture completes.

MIGRATION NOTES:

* The UI remains at `/ui/` and is delivered from the same executable as the server.
* Existing integrations that customize or automate the inherited Ember DOM must be updated for the Wander UI.
* Migration is supported from open-source Nomad 1.6.5 with a tested backup and rollback path. State from later Nomad or Enterprise-only releases is outside the 0.1.0 compatibility contract.
* The executable, packages, containers, services, documentation, module path, browser cookies, and visible product identity use Wander names. Inherited operational interfaces retain their Nomad-compatible names, and Wander environment aliases do not replace `NOMAD_*` compatibility variables.
* Dark mode is intentionally deferred until the complete interface can switch themes consistently. Enterprise optimization/recommendation UI and namespace CRUD are not part of the Nomad 1.6.5 OSS baseline and are not exposed.
* Historical entries below 0.1.0 describe the inherited Nomad codebase through v1.6.5; later Nomad code is not part of Wander.

## 1.6.5 (December 13, 2023)

BUG FIXES:

* cli: Fix a bug in the `var put` command which prevented combining items as CLI arguments and other parameters as flags [[GH-19423](https://github.com/hashicorp/nomad/issues/19423)]
* client: remove incomplete allocation entries from client state database during client restarts [[GH-16638](https://github.com/hashicorp/nomad/issues/16638)]
* connect: Fixed a bug where deployments would not wait for Connect sidecar task health checks to pass [[GH-19334](https://github.com/hashicorp/nomad/issues/19334)]
* consul: uses token namespace to fetch policies for verification [[GH-18516](https://github.com/hashicorp/nomad/issues/18516)]
* csi: Added validation to `csi_plugin` blocks to prevent `stage_publish_base_dir` from being a subdirectory of `mount_dir` [[GH-19441](https://github.com/hashicorp/nomad/issues/19441)]
* metrics: Revert upgrade of `go-metrics` to fix an issue where metrics from dependencies, such as raft, were no longer emitted [[GH-19375](https://github.com/hashicorp/nomad/issues/19375)]

## 1.6.4 (December 07, 2023)

BREAKING CHANGES:

* core: Honor job's namespace when checking `distinct_hosts` feasibility [[GH-19004](https://github.com/hashicorp/nomad/issues/19004)]

SECURITY:

* build: Update to go1.21.4 to resolve Windows path validation CVE in Go [[GH-19013](https://github.com/hashicorp/nomad/issues/19013)]
* build: Update to go1.21.5 to resolve Windows path validation CVE in Go [[GH-19320](https://github.com/hashicorp/nomad/issues/19320)]

IMPROVEMENTS:

* cli: Add file prediction for operator raft/snapshot commands [[GH-18901](https://github.com/hashicorp/nomad/issues/18901)]
* ui: color-code node and server status cells [[GH-18318](https://github.com/hashicorp/nomad/issues/18318)]
* ui: show plan output warnings alongside placement failures and dry-run info when running a job through the web ui [[GH-19225](https://github.com/hashicorp/nomad/issues/19225)]

BUG FIXES:

* agent: Correct websocket status code handling [[GH-19172](https://github.com/hashicorp/nomad/issues/19172)]
* api: Fix panic in `Allocation.Stub` method when `Job` is unset [[GH-19115](https://github.com/hashicorp/nomad/issues/19115)]
* cli: Fixed a bug that caused the `nomad job restart` command to miscount the allocations to restart [[GH-19155](https://github.com/hashicorp/nomad/issues/19155)]
* cli: Fixed a panic when the `nomad job restart` command received an interrupt signal while waiting for an answer [[GH-19154](https://github.com/hashicorp/nomad/issues/19154)]
* cli: Fixed the `nomad job restart` command to create replacements for batch and system jobs and to prevent sysbatch jobs from being rescheduled since they never create replacements [[GH-19147](https://github.com/hashicorp/nomad/issues/19147)]
* client: Fixed a bug where client API calls would fail incorrectly with permission denied errors when using ACL tokens with dangling policies [[GH-18972](https://github.com/hashicorp/nomad/issues/18972)]
* core: Fix incorrect submit time for stopped jobs [[GH-18967](https://github.com/hashicorp/nomad/issues/18967)]
* ui: Fixed an issue where purging a job with a namespace did not process correctly [[GH-19139](https://github.com/hashicorp/nomad/issues/19139)]
* ui: fix an issue where starting a stopped job with default-less variables would not retain those variables when done via the job page start button in the web ui [[GH-19220](https://github.com/hashicorp/nomad/issues/19220)]
* ui: fix the job auto-linked variable path name when user lacks variable write permissions [[GH-18598](https://github.com/hashicorp/nomad/issues/18598)]
* variables: Fixed a bug where poststop tasks were not allowed access to Variables [[GH-19270](https://github.com/hashicorp/nomad/issues/19270)]
* vault: Fixed a bug where poststop tasks would not get a Vault token [[GH-19268](https://github.com/hashicorp/nomad/issues/19268)]
* vault: Fixed an issue that could cause Nomad to attempt to renew a Vault token that is already expired [[GH-18985](https://github.com/hashicorp/nomad/issues/18985)]

## 1.6.3 (October 30, 2023)

SECURITY:

* build: Update to Go 1.21.3 [[GH-18717](https://github.com/hashicorp/nomad/issues/18717)]

IMPROVEMENTS:

* agent: Added config option to enable file and line log detail [[GH-18768](https://github.com/hashicorp/nomad/issues/18768)]
* api: Added support for the `log_include_location` query parameter within the
`/v1/agent/monitor` HTTP endpoint [[GH-18795](https://github.com/hashicorp/nomad/issues/18795)]
* cli: Add `-prune` flag to `nomad operator force-leave` command [[GH-18463](https://github.com/hashicorp/nomad/issues/18463)]
* cli: Added `log-include-location` flag to the `monitor` command [[GH-18795](https://github.com/hashicorp/nomad/issues/18795)]
* cli: Added `log-include-location` flag to the `operator debug` command [[GH-18795](https://github.com/hashicorp/nomad/issues/18795)]
* csi: add ability to expand the size of volumes for plugins that support it [[GH-18359](https://github.com/hashicorp/nomad/issues/18359)]
* template: reduce memory usage associated with communicating with the Nomad API [[GH-18524](https://github.com/hashicorp/nomad/issues/18524)]
* ui: observe a token's roles' rules in the UI and add an interface for managing tokens, roles, and policies [[GH-17770](https://github.com/hashicorp/nomad/issues/17770)]

BUG FIXES:

* build: Add `timetzdata` Go build tag on Windows binaries to embed time zone data so periodic jobs are able to specify a time zone value on Windows environments [[GH-18676](https://github.com/hashicorp/nomad/issues/18676)]
* cli: Fixed an unexpected behavior of the `nomad acl token update` command that could cause a management token to be downgraded to client on update [[GH-18689](https://github.com/hashicorp/nomad/issues/18689)]
* cli: Use same offset when following single or multiple alloc logs [[GH-18604](https://github.com/hashicorp/nomad/issues/18604)]
* cli: ensure HCL env vars are added to the job submission object in the `job run` command [[GH-18832](https://github.com/hashicorp/nomad/issues/18832)]
* client: ensure null dynamic node metadata values are removed from memory [[GH-18664](https://github.com/hashicorp/nomad/issues/18664)]
* client: prevent tasks from starting without the prestart hooks running [[GH-18662](https://github.com/hashicorp/nomad/issues/18662)]
* metrics: Fixed a bug where CPU counters could report errors for negative values [[GH-18835](https://github.com/hashicorp/nomad/issues/18835)]
* scaling: Unblock blocking queries to /v1/job/{job-id}/scale if the job goes away [[GH-18637](https://github.com/hashicorp/nomad/issues/18637)]
* scheduler (Enterprise): auto-unblock evals with associated quotas when node resources are freed up [[GH-18838](https://github.com/hashicorp/nomad/issues/18838)]
* scheduler: Ensure duplicate allocation IDs are tracked and fixed when performing job updates [[GH-18873](https://github.com/hashicorp/nomad/issues/18873)]
* server: Fixed a bug where Raft server configuration parameters were not correctly merged [[GH-18494](https://github.com/hashicorp/nomad/issues/18494)]
* services: use interpolated address when performing nomad service health checks [[GH-18584](https://github.com/hashicorp/nomad/issues/18584)]
* ui: using start/stop from the job page in the UI will no longer fail when the job lacks HCL submission data [[GH-18621](https://github.com/hashicorp/nomad/issues/18621)]

## 1.6.2 (September 13, 2023)

IMPROVEMENTS:

* build: Update to Go 1.21.0 [[GH-18184](https://github.com/hashicorp/nomad/issues/18184)]
* cli: support wildcard namespaces in alloc subcommands when the `-job` flag is used [[GH-18095](https://github.com/hashicorp/nomad/issues/18095)]
* config: Added an option to configure how many historic versions of jobs are retained in the state store [[GH-17939](https://github.com/hashicorp/nomad/issues/17939)]
* consul/connect: Added support for `DestinationPeer`, `DestinationType`, `LocalBindSocketPath`, and `LocalBindSocketMode` in upstream block [[GH-16745](https://github.com/hashicorp/nomad/issues/16745)]
* jobspec: Add 'crons' field for multiple `cron` expressions [[GH-17858](https://github.com/hashicorp/nomad/issues/17858)]
* jobspec: Add new parameter `render_templates` for `restart` block to allow explicit re-render of templates on task restart. The default value is `false` and is fully backward compatible [[GH-18054](https://github.com/hashicorp/nomad/issues/18054)]
* jobspec: add `node_pool` as a valid field [[GH-18366](https://github.com/hashicorp/nomad/issues/18366)]
* raft: remove use of deprecated Leader func [[GH-18352](https://github.com/hashicorp/nomad/issues/18352)]
* status: go-getter failure reason now shown in `alloc status` [[GH-18444](https://github.com/hashicorp/nomad/issues/18444)]
* ui: Added configurable content security policy header [[GH-18085](https://github.com/hashicorp/nomad/issues/18085)]
* ui: adds a new Variables page to all job pages [[GH-17964](https://github.com/hashicorp/nomad/issues/17964)]
* ui: adds keyboard commands for pagination on lists using [[ and ]] [[GH-18210](https://github.com/hashicorp/nomad/issues/18210)]
* ui: sort variable key/values alphabetically by key when editing [[GH-18051](https://github.com/hashicorp/nomad/issues/18051)]
* ui: trim variable path names before saving [[GH-18198](https://github.com/hashicorp/nomad/issues/18198)]

BUG FIXES:

* acl: Fixed a bug where ACL tokens linked to ACL roles containing duplicate policies would cause erronous permission denined responses [[GH-18419](https://github.com/hashicorp/nomad/issues/18419)]
* cli: Add missing help message for the `-consul-namespace` flag in the `nomad job run` command [[GH-18081](https://github.com/hashicorp/nomad/issues/18081)]
* cli: Fix panic in `alloc logs` command when receiving empty stdout or stderr log frames [[GH-17815](https://github.com/hashicorp/nomad/issues/17815)]
* cli: Fixed a bug that prevented CSI volumes in namespaces other than `default` from being displayed in the `nomad node status -verbose` output [[GH-17925](https://github.com/hashicorp/nomad/issues/17925)]
* cli: Snapshot name is required in `volume snapshot create` command [[GH-17958](https://github.com/hashicorp/nomad/issues/17958)]
* client: Fixed a bug where the state of poststop tasks could be corrupted by client gc [[GH-17971](https://github.com/hashicorp/nomad/issues/17971)]
* client: Ignore stale server updates to prevent GCing allocations that should be running [[GH-18269](https://github.com/hashicorp/nomad/issues/18269)]
* client: return 404 instead of 500 when trying to access logs and files from allocations that have been garbage collected [[GH-18232](https://github.com/hashicorp/nomad/issues/18232)]
* core: Fixed a bug where exponential backoff could result in excessive CPU usage [[GH-18200](https://github.com/hashicorp/nomad/issues/18200)]
* csi: fixed a bug that could case a panic when deleting volumes [[GH-18234](https://github.com/hashicorp/nomad/issues/18234)]
* fingerprint: fix 'default' alias not being added to interface specified by network_interface [[GH-18096](https://github.com/hashicorp/nomad/issues/18096)]
* jobspec: Add diff for Task Group scaling block [[GH-18332](https://github.com/hashicorp/nomad/issues/18332)]
* migration: Fixed a bug where previous alloc logs were destroyed when migrating ephemeral_disk on the same client [[GH-18108](https://github.com/hashicorp/nomad/issues/18108)]
* scheduler: Fixed a bug where device IDs were not correctly filtered in constraints [[GH-18141](https://github.com/hashicorp/nomad/issues/18141)]
* services: Add validation message when `tls_skip_verify` is set to `true` on a Nomad service [[GH-18333](https://github.com/hashicorp/nomad/issues/18333)]
* ui: maintain HCL2 jobspec when using Start Job in the web ui [[GH-18120](https://github.com/hashicorp/nomad/issues/18120)]
* ui: search results are no longer overridden by sorting preferences on the jobs index page [[GH-18053](https://github.com/hashicorp/nomad/issues/18053)]

## 1.6.1 (July 21, 2023)

IMPROVEMENTS:

* cli: Display volume namespace on `nomad volume status` and `nomad node status` output [[GH-17911](https://github.com/hashicorp/nomad/issues/17911)]
* cpustats: Use config "cpu_total_compute" (if set) for all CPU statistics [[GH-17628](https://github.com/hashicorp/nomad/issues/17628)]
* metrics: Add `allocs.memory.max_allocated` to report the value of tasks' `memory_max` resource value [[GH-17938](https://github.com/hashicorp/nomad/issues/17938)]
* ui: added a button to copy variable path to clipboard [[GH-17935](https://github.com/hashicorp/nomad/issues/17935)]
* ui: adds a keyboard shortcut for Create Variable [[GH-17932](https://github.com/hashicorp/nomad/issues/17932)]
* ui: if a job is remotely purged while you're actively on it, it will let you know and re-route you to the index page [[GH-17915](https://github.com/hashicorp/nomad/issues/17915)]
* ui: indicate that nomad/jobs as a variable path is auto-accessible by all nomad jobs [[GH-17933](https://github.com/hashicorp/nomad/issues/17933)]

BUG FIXES:

* core: Fixed a bug where namespaces were not canonicalized on snapshot restore, resulting in potential nil access panic [[GH-18017](https://github.com/hashicorp/nomad/issues/18017)]
* csi: Fixed a bug in sending concurrent requests to CSI controller plugins by serializing them per plugin [[GH-17996](https://github.com/hashicorp/nomad/issues/17996)]
* csi: Fixed a bug where CSI controller requests could be sent to unhealthy plugins [[GH-17996](https://github.com/hashicorp/nomad/issues/17996)]
* csi: Fixed a bug where CSI controller requests could not be sent to controllers on nodes ineligible for scheduling [[GH-17996](https://github.com/hashicorp/nomad/issues/17996)]
* services: Fixed a bug that prevented passing query parameters in Nomad native service discovery HTTP health check paths [[GH-17936](https://github.com/hashicorp/nomad/issues/17936)]
* ui: Fixed a bug that could cause an error when accessing a region running versions of Nomad prior to 1.6.0 [[GH-18021](https://github.com/hashicorp/nomad/issues/18021)]
* ui: Fixed a bug that prevented nodes from being filtered by the "Ineligible" and "Draining" state filters [[GH-17940](https://github.com/hashicorp/nomad/issues/17940)]
* ui: Fixed error handling for cross-region requests when the receiving region does not implement the endpoint being requested [[GH-18020](https://github.com/hashicorp/nomad/issues/18020)]

## 1.6.0 (July 18, 2023)

FEATURES:

* **Node Pools**: Allow cluster operators to partition Nomad clients and control which jobs are allowed to run in each pool. [[GH-11041](https://github.com/hashicorp/nomad/issues/11041)]

BREAKING CHANGES:

* acl: Job evaluate endpoint now requires `submit-job` instead of `read-job` capability [[GH-16463](https://github.com/hashicorp/nomad/issues/16463)]

SECURITY:

* acl: Fixed a bug where a namespace ACL policy without label was applied to an unexpected namespace. [CVE-2023-3072](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2023-3072) [[GH-17908](https://github.com/hashicorp/nomad/issues/17908)]
* search: Fixed a bug where ACL did not filter plugin and variable names in search endpoint. [CVE-2023-3300](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2023-3300) [[GH-17906](https://github.com/hashicorp/nomad/issues/17906)]
* sentinel (Enterprise): Fixed a bug where ACL tokens could be exfiltrated via Sentinel logs [CVE-2023-3299](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2023-3299) [[GH-17907](https://github.com/hashicorp/nomad/issues/17907)]

IMPROVEMENTS:

* agent: Display server node ID in agent configuration at startup [[GH-17084](https://github.com/hashicorp/nomad/issues/17084)]
* api: enable support for storing original job source [[GH-16763](https://github.com/hashicorp/nomad/issues/16763)]
* api: return a structured error for unexpected responses [[GH-16743](https://github.com/hashicorp/nomad/issues/16743)]
* build: Publish official Docker images with the Nomad CLI [[GH-17017](https://github.com/hashicorp/nomad/issues/17017)]
* checks: Added support for Consul check field tls_server_name [[GH-17334](https://github.com/hashicorp/nomad/issues/17334)]
* cli: Add `-quiet` flag to `nomad var init` command [[GH-17526](https://github.com/hashicorp/nomad/issues/17526)]
* cli: Add check for missing host volume `path` in `nomad config validate` command [[GH-17393](https://github.com/hashicorp/nomad/issues/17393)]
* cli: Add leader status to output of `nomad server members -json` [[GH-17138](https://github.com/hashicorp/nomad/issues/17138)]
* cli: Add the ability to customize the details of the CA when running `nomad tls ca create` [[GH-17309](https://github.com/hashicorp/nomad/issues/17309)]
* cli: Sort output by Node name of the command `nomad operator raft list-peers` [[GH-16221](https://github.com/hashicorp/nomad/issues/16221)]
* cli: `job plan` help text for running the plan now includes the `-namespace` flag [[GH-16243](https://github.com/hashicorp/nomad/issues/16243)]
* client: check kernel module in `/sys/module` to help with WSL2 bridge networking [[GH-17306](https://github.com/hashicorp/nomad/issues/17306)]
* client: de-duplicate allocation client status updates and prevent allocation client status updates from being sent until clients have first synchronized with the server [[GH-17074](https://github.com/hashicorp/nomad/issues/17074)]
* client: prioritize allocation updates to reduce Raft and RPC load [[GH-17354](https://github.com/hashicorp/nomad/issues/17354)]
* cni: Ensure to setup CNI addresses in deterministic order [[GH-17766](https://github.com/hashicorp/nomad/issues/17766)]
* connect: Auto detect when to use podman for connect sidecar proxies [[GH-17065](https://github.com/hashicorp/nomad/issues/17065)]
* connect: do not restrict automatic envoy versioning to docker driver [[GH-17041](https://github.com/hashicorp/nomad/issues/17041)]
* connect: use full docker.io prefixed name for envoy image references [[GH-17045](https://github.com/hashicorp/nomad/issues/17045)]
* deploymentwatcher: Allow deployments to fail early when running out of reschedule attempts [[GH-17341](https://github.com/hashicorp/nomad/issues/17341)]
* deps: Updated Vault SDK to 0.9.0 [[GH-17281](https://github.com/hashicorp/nomad/issues/17281)]
* deps: Updated consul-template to v0.31.0 [[GH-16908](https://github.com/hashicorp/nomad/issues/16908)]
* deps: update docker to 23.0.3 [[GH-16862](https://github.com/hashicorp/nomad/issues/16862)]
* deps: update github.com/hashicorp/raft from 1.3.11 to 1.5.0 [[GH-17421](https://github.com/hashicorp/nomad/issues/17421)]
* deps: update go.etcd.io/bbolt from 1.3.6 to 1.3.7 [[GH-16228](https://github.com/hashicorp/nomad/issues/16228)]
* docker: Add `group_add` configuration [[GH-17313](https://github.com/hashicorp/nomad/issues/17313)]
* docker: Added option for labeling container with parent job ID of periodic/dispatch jobs [[GH-17843](https://github.com/hashicorp/nomad/issues/17843)]
* drivers: Add `DisableLogCollection` to task driver capabilities interface [[GH-17196](https://github.com/hashicorp/nomad/issues/17196)]
* metrics: add "total_ticks_count" counter for allocs/host CPU usage [[GH-17579](https://github.com/hashicorp/nomad/issues/17579)]
* runtime: Added 'os.build' attribute to node fingerprint on windows os [[GH-17576](https://github.com/hashicorp/nomad/issues/17576)]
* ui: Added a new Job Status Panel that helps show allocation status throughout a deployment and in steady state [[GH-16134](https://github.com/hashicorp/nomad/issues/16134)]
* ui: Adds a Download as .nomad.hcl button to jobspec editing in the UI [[GH-17752](https://github.com/hashicorp/nomad/issues/17752)]
* ui: Job status and deployment redesign [[GH-16932](https://github.com/hashicorp/nomad/issues/16932)]
* ui: Restyles "toast" notifications in the web UI with the Helios Design System [[GH-16099](https://github.com/hashicorp/nomad/issues/16099)]
* ui: add tooltips to the node and datacenter labels in the Topology page [[GH-17647](https://github.com/hashicorp/nomad/issues/17647)]
* ui: adds a toggle and localStorage property to Word Wrap logs and job definitions [[GH-17754](https://github.com/hashicorp/nomad/issues/17754)]
* ui: adds keyboard nav for switching between regions by pressing "r 1", "r 2", etc. [[GH-17169](https://github.com/hashicorp/nomad/issues/17169)]
* ui: affix page header to the top of the browser window to handle browser extension push-down gracefully [[GH-17783](https://github.com/hashicorp/nomad/issues/17783)]
* ui: change token input type from text to password [[GH-17345](https://github.com/hashicorp/nomad/issues/17345)]
* ui: remove namespace, type, and priority columns from child job table [[GH-17645](https://github.com/hashicorp/nomad/issues/17645)]
* vault: Add new configuration `disable_file` to prevent access to the Vault token by tasks that use `image` filesystem isolation [[GH-13343](https://github.com/hashicorp/nomad/issues/13343)]

DEPRECATIONS:

* envoy: remove support for envoy fallback image [[GH-17044](https://github.com/hashicorp/nomad/issues/17044)]

BUG FIXES:

* api: Fixed a bug that caused a panic when calling the `Jobs().Plan()` function with a job missing an ID [[GH-17689](https://github.com/hashicorp/nomad/issues/17689)]
* api: add missing constant for unknown allocation status [[GH-17726](https://github.com/hashicorp/nomad/issues/17726)]
* api: add missing field NetworkStatus for Allocation [[GH-17280](https://github.com/hashicorp/nomad/issues/17280)]
* cgroups: Fixed a bug removing all DevicesSets when alloc is created/removed [[GH-17535](https://github.com/hashicorp/nomad/issues/17535)]
* cli: Fix a panic in the `nomad job restart` command when monitoring replacement allocations [[GH-17346](https://github.com/hashicorp/nomad/issues/17346)]
* cli: Output error messages during deployment monitoring [[GH-17348](https://github.com/hashicorp/nomad/issues/17348)]
* client: Fixed a bug where Nomad incorrectly wrote to memory swappiness cgroup on old kernels [[GH-17625](https://github.com/hashicorp/nomad/issues/17625)]
* client: Fixed a bug where agent would panic during drain incurred by shutdown [[GH-17450](https://github.com/hashicorp/nomad/issues/17450)]
* client: fixed a bug that prevented Nomad from fingerprinting Consul 1.13.8 correctly [[GH-17349](https://github.com/hashicorp/nomad/issues/17349)]
* consul: Fixed a bug where Nomad would repeatedly try to revoke successfully revoked SI tokens [[GH-17847](https://github.com/hashicorp/nomad/issues/17847)]
* core: Fix panic around client deregistration and pending heartbeats [[GH-17316](https://github.com/hashicorp/nomad/issues/17316)]
* core: fixed a bug that caused job validation to fail when a task with `kill_timeout` was placed inside a group with `update.progress_deadline` set to 0 [[GH-17342](https://github.com/hashicorp/nomad/issues/17342)]
* csi: Fixed a bug where CSI volumes would fail to restore during client restarts [[GH-17840](https://github.com/hashicorp/nomad/issues/17840)]
* docker: Fixed a bug where network pause container would not be removed after node restart [[GH-17455](https://github.com/hashicorp/nomad/issues/17455)]
* drivers/docker: Fixed a bug where long-running docker operations would incorrectly timeout [[GH-17731](https://github.com/hashicorp/nomad/issues/17731)]
* identity: Fixed a bug where workload identities for periodic and dispatch jobs would not have access to their parent job's ACL policy [[GH-17018](https://github.com/hashicorp/nomad/issues/17018)]
* replication: Fix a potential panic when a non-authoritative region is upgraded and a server with the new version becomes the leader. [[GH-17476](https://github.com/hashicorp/nomad/issues/17476)]
* scheduler: Fixed a panic when a node has only one configured dynamic port [[GH-17619](https://github.com/hashicorp/nomad/issues/17619)]
* tls: Fixed a bug where the `nomad tls cert` command did not create certificates with the correct SANs for them to work with non default domain and region names. [[GH-16959](https://github.com/hashicorp/nomad/issues/16959)]
* ui: dont show a service as healthy when its parent allocation stops running [[GH-17465](https://github.com/hashicorp/nomad/issues/17465)]
* ui: fix a mirage-only issue where our mock token logs repeated unnecessarily [[GH-17010](https://github.com/hashicorp/nomad/issues/17010)]
* ui: fixed a handful of UX-related bugs during variable editing [[GH-17319](https://github.com/hashicorp/nomad/issues/17319)]
* ui: fixes an issue where the allocations table on child (periodic, parameterized) job pages wouldn't update when accessed via their parent [[GH-17214](https://github.com/hashicorp/nomad/issues/17214)]
* ui: preserve newlines when displaying shown variables in non-json mode [[GH-17343](https://github.com/hashicorp/nomad/issues/17343)]

## 1.6.0 (Unreleased)

FEATURES:

* **Node Pools**: Allow cluster operators to partition Nomad clients and control which jobs are allowed to run in each pool. [[GH-11041](https://github.com/hashicorp/nomad/issues/11041)]

BREAKING CHANGES:

* acl: Job evaluate endpoint now requires `submit-job` instead of `read-job` capability [[GH-16463](https://github.com/hashicorp/nomad/issues/16463)]

IMPROVEMENTS:

* agent: Display server node ID in agent configuration at startup [[GH-17084](https://github.com/hashicorp/nomad/issues/17084)]
* api: enable support for storing original job source [[GH-16763](https://github.com/hashicorp/nomad/issues/16763)]
* api: return a structured error for unexpected responses [[GH-16743](https://github.com/hashicorp/nomad/issues/16743)]
* build: Publish official Docker images with the Nomad CLI [[GH-17017](https://github.com/hashicorp/nomad/issues/17017)]
* checks: Added support for Consul check field tls_server_name [[GH-17334](https://github.com/hashicorp/nomad/issues/17334)]
* cli: Add `-quiet` flag to `nomad var init` command [[GH-17526](https://github.com/hashicorp/nomad/issues/17526)]
* cli: Add check for missing host volume `path` in `nomad config validate` command [[GH-17393](https://github.com/hashicorp/nomad/issues/17393)]
* cli: Add leader status to output of `nomad server members -json` [[GH-17138](https://github.com/hashicorp/nomad/issues/17138)]
* cli: Add the ability to customize the details of the CA when running `nomad tls ca create` [[GH-17309](https://github.com/hashicorp/nomad/issues/17309)]
* cli: Sort output by Node name of the command `nomad operator raft list-peers` [[GH-16221](https://github.com/hashicorp/nomad/issues/16221)]
* cli: `job plan` help text for running the plan now includes the `-namespace` flag [[GH-16243](https://github.com/hashicorp/nomad/issues/16243)]
* client: check kernel module in `/sys/module` to help with WSL2 bridge networking [[GH-17306](https://github.com/hashicorp/nomad/issues/17306)]
* client: de-duplicate allocation client status updates and prevent allocation client status updates from being sent until clients have first synchronized with the server [[GH-17074](https://github.com/hashicorp/nomad/issues/17074)]
* client: prioritize allocation updates to reduce Raft and RPC load [[GH-17354](https://github.com/hashicorp/nomad/issues/17354)]
* cni: Ensure to setup CNI addresses in deterministic order [[GH-17766](https://github.com/hashicorp/nomad/issues/17766)]
* connect: Auto detect when to use podman for connect sidecar proxies [[GH-17065](https://github.com/hashicorp/nomad/issues/17065)]
* connect: do not restrict automatic envoy versioning to docker driver [[GH-17041](https://github.com/hashicorp/nomad/issues/17041)]
* connect: use full docker.io prefixed name for envoy image references [[GH-17045](https://github.com/hashicorp/nomad/issues/17045)]
* deploymentwatcher: Allow deployments to fail early when running out of reschedule attempts [[GH-17341](https://github.com/hashicorp/nomad/issues/17341)]
* deps: Updated Vault SDK to 0.9.0 [[GH-17281](https://github.com/hashicorp/nomad/issues/17281)]
* deps: Updated consul-template to v0.31.0 [[GH-16908](https://github.com/hashicorp/nomad/issues/16908)]
* deps: update docker to 23.0.3 [[GH-16862](https://github.com/hashicorp/nomad/issues/16862)]
* deps: update github.com/hashicorp/raft from 1.3.11 to 1.5.0 [[GH-17421](https://github.com/hashicorp/nomad/issues/17421)]
* deps: update go.etcd.io/bbolt from 1.3.6 to 1.3.7 [[GH-16228](https://github.com/hashicorp/nomad/issues/16228)]
* docker: Add `group_add` configuration [[GH-17313](https://github.com/hashicorp/nomad/issues/17313)]
* docker: Added option for labeling container with parent job ID of periodic/dispatch jobs [[GH-17843](https://github.com/hashicorp/nomad/issues/17843)]
* drivers: Add `DisableLogCollection` to task driver capabilities interface [[GH-17196](https://github.com/hashicorp/nomad/issues/17196)]
* metrics: add "total_ticks_count" counter for allocs/host CPU usage [[GH-17579](https://github.com/hashicorp/nomad/issues/17579)]
* runtime: Added 'os.build' attribute to node fingerprint on windows os [[GH-17576](https://github.com/hashicorp/nomad/issues/17576)]
* ui: Added a new Job Status Panel that helps show allocation status throughout a deployment and in steady state [[GH-16134](https://github.com/hashicorp/nomad/issues/16134)]
* ui: Adds a Download as .nomad.hcl button to jobspec editing in the UI [[GH-17752](https://github.com/hashicorp/nomad/issues/17752)]
* ui: Job status and deployment redesign [[GH-16932](https://github.com/hashicorp/nomad/issues/16932)]
* ui: Restyles "toast" notifications in the web UI with the Helios Design System [[GH-16099](https://github.com/hashicorp/nomad/issues/16099)]
* ui: add tooltips to the node and datacenter labels in the Topology page [[GH-17647](https://github.com/hashicorp/nomad/issues/17647)]
* ui: adds a toggle and localStorage property to Word Wrap logs and job definitions [[GH-17754](https://github.com/hashicorp/nomad/issues/17754)]
* ui: adds keyboard nav for switching between regions by pressing "r 1", "r 2", etc. [[GH-17169](https://github.com/hashicorp/nomad/issues/17169)]
* ui: affix page header to the top of the browser window to handle browser extension push-down gracefully [[GH-17783](https://github.com/hashicorp/nomad/issues/17783)]
* ui: change token input type from text to password [[GH-17345](https://github.com/hashicorp/nomad/issues/17345)]
* ui: remove namespace, type, and priority columns from child job table [[GH-17645](https://github.com/hashicorp/nomad/issues/17645)]
* vault: Add new configuration `disable_file` to prevent access to the Vault token by tasks that use `image` filesystem isolation [[GH-13343](https://github.com/hashicorp/nomad/issues/13343)]

DEPRECATIONS:

* envoy: remove support for envoy fallback image [[GH-17044](https://github.com/hashicorp/nomad/issues/17044)]

BUG FIXES:

* api: Fixed a bug that caused a panic when calling the `Jobs().Plan()` function with a job missing an ID [[GH-17689](https://github.com/hashicorp/nomad/issues/17689)]
* api: add missing constant for unknown allocation status [[GH-17726](https://github.com/hashicorp/nomad/issues/17726)]
* api: add missing field NetworkStatus for Allocation [[GH-17280](https://github.com/hashicorp/nomad/issues/17280)]
* cgroups: Fixed a bug removing all DevicesSets when alloc is created/removed [[GH-17535](https://github.com/hashicorp/nomad/issues/17535)]
* cli: Fix a panic in the `nomad job restart` command when monitoring replacement allocations [[GH-17346](https://github.com/hashicorp/nomad/issues/17346)]
* cli: Output error messages during deployment monitoring [[GH-17348](https://github.com/hashicorp/nomad/issues/17348)]
* client: Fixed a bug where Nomad incorrectly wrote to memory swappiness cgroup on old kernels [[GH-17625](https://github.com/hashicorp/nomad/issues/17625)]
* client: Fixed a bug where agent would panic during drain incurred by shutdown [[GH-17450](https://github.com/hashicorp/nomad/issues/17450)]
* client: fixed a bug that prevented Nomad from fingerprinting Consul 1.13.8 correctly [[GH-17349](https://github.com/hashicorp/nomad/issues/17349)]
* consul: Fixed a bug where Nomad would repeatedly try to revoke successfully revoked SI tokens [[GH-17847](https://github.com/hashicorp/nomad/issues/17847)]
* core: Fix panic around client deregistration and pending heartbeats [[GH-17316](https://github.com/hashicorp/nomad/issues/17316)]
* core: fixed a bug that caused job validation to fail when a task with `kill_timeout` was placed inside a group with `update.progress_deadline` set to 0 [[GH-17342](https://github.com/hashicorp/nomad/issues/17342)]
* csi: Fixed a bug where CSI volumes would fail to restore during client restarts [[GH-17840](https://github.com/hashicorp/nomad/issues/17840)]
* docker: Fixed a bug where network pause container would not be removed after node restart [[GH-17455](https://github.com/hashicorp/nomad/issues/17455)]
* drivers/docker: Fixed a bug where long-running docker operations would incorrectly timeout [[GH-17731](https://github.com/hashicorp/nomad/issues/17731)]
* identity: Fixed a bug where workload identities for periodic and dispatch jobs would not have access to their parent job's ACL policy [[GH-17018](https://github.com/hashicorp/nomad/issues/17018)]
* replication: Fix a potential panic when a non-authoritative region is upgraded and a server with the new version becomes the leader. [[GH-17476](https://github.com/hashicorp/nomad/issues/17476)]
* scheduler: Fixed a panic when a node has only one configured dynamic port [[GH-17619](https://github.com/hashicorp/nomad/issues/17619)]
* tls: Fixed a bug where the `nomad tls cert` command did not create certificates with the correct SANs for them to work with non default domain and region names. [[GH-16959](https://github.com/hashicorp/nomad/issues/16959)]
* ui: dont show a service as healthy when its parent allocation stops running [[GH-17465](https://github.com/hashicorp/nomad/issues/17465)]
* ui: fix a mirage-only issue where our mock token logs repeated unnecessarily [[GH-17010](https://github.com/hashicorp/nomad/issues/17010)]
* ui: fixed a handful of UX-related bugs during variable editing [[GH-17319](https://github.com/hashicorp/nomad/issues/17319)]
* ui: fixes an issue where the allocations table on child (periodic, parameterized) job pages wouldn't update when accessed via their parent [[GH-17214](https://github.com/hashicorp/nomad/issues/17214)]
* ui: preserve newlines when displaying shown variables in non-json mode [[GH-17343](https://github.com/hashicorp/nomad/issues/17343)]

## 1.5.6 (May 19, 2023)

IMPROVEMENTS:

* core: Prevent `task.kill_timeout` being greater than `update.progress_deadline` [[GH-16761](https://github.com/hashicorp/nomad/issues/16761)]

BUG FIXES:

* bug: Corrected status description and modification time for canceled evaluations [[GH-17071](https://github.com/hashicorp/nomad/issues/17071)]
* build: Linux packages now have vendor label and set the default label to HashiCorp. This fix is implemented for any future releases, but will not be updated for historical releases [[GH-16071](https://github.com/hashicorp/nomad/issues/16071)]
* client: Fixed a bug where restarting a terminal allocation turns it into a zombie where allocation and task hooks will run unexpectedly [[GH-17175](https://github.com/hashicorp/nomad/issues/17175)]
* client: clean up resources upon failure to restore task during client restart [[GH-17104](https://github.com/hashicorp/nomad/issues/17104)]
* logs: Fixed a bug where disabling log collection would prevent Windows tasks from starting [[GH-17199](https://github.com/hashicorp/nomad/issues/17199)]
* scale: Fixed a bug where evals could be created with the wrong type [[GH-17092](https://github.com/hashicorp/nomad/issues/17092)]
* scheduler: Fixed a bug where implicit `spread` targets were treated as separate targets for scoring [[GH-17195](https://github.com/hashicorp/nomad/issues/17195)]
* scheduler: Fixed a bug where scores for spread scheduling could be -Inf [[GH-17198](https://github.com/hashicorp/nomad/issues/17198)]
* services: Fixed a bug preventing group service deregistrations after alloc restarts [[GH-16905](https://github.com/hashicorp/nomad/issues/16905)]

## 1.5.5 (May 05, 2023)

BUG FIXES:

* logging: Fixed a bug where alloc logs would not be collected after an upgrade to 1.5.4 [[GH-17087](https://github.com/hashicorp/nomad/issues/17087)]

## 1.5.4 (May 02, 2023)

BREAKING CHANGES:

* artifact: environment variables no longer inherited by default from Nomad client [[GH-15514](https://github.com/hashicorp/nomad/issues/15514)]

IMPROVEMENTS:

* acl: New auth-method type: JWT [[GH-15897](https://github.com/hashicorp/nomad/issues/15897)]
* build: Update from Go 1.20.3 to Go 1.20.4 [[GH-17056](https://github.com/hashicorp/nomad/issues/17056)]
* cli: Added new `nomad job restart` command to restart all allocations for a job [[GH-16278](https://github.com/hashicorp/nomad/issues/16278)]
* cli: stream both stdout and stderr logs by default when following an allocation [[GH-16556](https://github.com/hashicorp/nomad/issues/16556)]
* client/fingerprint: detect fastest cpu core during cpu performance fallback [[GH-16740](https://github.com/hashicorp/nomad/issues/16740)]
* client: Added `drain_on_shutdown` configuration [[GH-16827](https://github.com/hashicorp/nomad/issues/16827)]
* connect: Added support for meta field on sidecar service block [[GH-16705](https://github.com/hashicorp/nomad/issues/16705)]
* dependency: update runc to 1.1.5 [[GH-16712](https://github.com/hashicorp/nomad/issues/16712)]
* driver/docker: Default `devices.container_path` to `devices.host_path` like Docker's CLI [[GH-16811](https://github.com/hashicorp/nomad/issues/16811)]
* ephemeral disk: migrate=true now implies sticky=true [[GH-16826](https://github.com/hashicorp/nomad/issues/16826)]
* fingerprint/cpu: correctly fingerprint P/E cores of Apple Silicon chips [[GH-16672](https://github.com/hashicorp/nomad/issues/16672)]
* jobspec: Added option for disabling task log collection in the `logs` block [[GH-16962](https://github.com/hashicorp/nomad/issues/16962)]
* license: show Terminated field in `license get` command [[GH-16892](https://github.com/hashicorp/nomad/issues/16892)]
* ui: Added copy-to-clipboard buttons to server and client pages [[GH-16548](https://github.com/hashicorp/nomad/issues/16548)]
* ui: added new keyboard commands for job start, stop, exec, and client metadata [[GH-16378](https://github.com/hashicorp/nomad/issues/16378)]

BUG FIXES:

* api: Fixed filtering on maps with missing keys [[GH-16991](https://github.com/hashicorp/nomad/issues/16991)]
* cli: Fix panic on job plan when -diff=false [[GH-16944](https://github.com/hashicorp/nomad/issues/16944)]
* client: Fix CNI plugin version fingerprint when output includes protocol version [[GH-16776](https://github.com/hashicorp/nomad/issues/16776)]
* client: Fix address for ports in IPv6 networks [[GH-16723](https://github.com/hashicorp/nomad/issues/16723)]
* client: Fixed a bug where restarting proxy sidecar tasks failed [[GH-16815](https://github.com/hashicorp/nomad/issues/16815)]
* client: Prevent a panic when an allocation has a legacy task-level bridge network and uses a driver that does not create a network namespace [[GH-16921](https://github.com/hashicorp/nomad/issues/16921)]
* client: Remove setting attributes when spawning the getter child [[GH-16791](https://github.com/hashicorp/nomad/issues/16791)]
* core: the deployment's list endpoint now supports look up by prefix using the wildcard for namespace [[GH-16792](https://github.com/hashicorp/nomad/issues/16792)]
* csi: gracefully recover tasks that use csi node plugins [[GH-16809](https://github.com/hashicorp/nomad/issues/16809)]
* docker: Fixed a bug where plugin config values were ignored [[GH-16713](https://github.com/hashicorp/nomad/issues/16713)]
* drain: Fixed a bug where drains would complete based on the server status and not the client status of an allocation [[GH-14348](https://github.com/hashicorp/nomad/issues/14348)]
* driver/exec: Fixed a bug where `cap_drop` and `cap_add` would not expand capabilities [[GH-16643](https://github.com/hashicorp/nomad/issues/16643)]
* fix: Added "/usr/libexec" to the landlocked directories the getter has access to [[GH-16900](https://github.com/hashicorp/nomad/issues/16900)]
* scale: Do not allow scale requests for jobs of type system [[GH-16969](https://github.com/hashicorp/nomad/issues/16969)]
* scheduler: Fix reconciliation of reconnecting allocs when the replacement allocations are not running [[GH-16609](https://github.com/hashicorp/nomad/issues/16609)]
* scheduler: honor false value for distinct_hosts constraint [[GH-16907](https://github.com/hashicorp/nomad/issues/16907)]
* server: Added verification of cron jobs already running before forcing new evals right after leader change [[GH-16583](https://github.com/hashicorp/nomad/issues/16583)]
* ui: Fix a visual bug where evaluation response wasn't scrollable in the Web UI. [[GH-16960](https://github.com/hashicorp/nomad/issues/16960)]

## 1.5.3 (April 04, 2023)

SECURITY:

* acl: Fixed a bug where unauthenticated HTTP API requests through the client could bypass ACL policy checking [CVE-2023-1782](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2023-1782) [[GH-16775](https://github.com/hashicorp/nomad/issues/16775)] [[GH-16775](https://github.com/hashicorp/nomad/issues/16775)]
* build: update to Go 1.20.3 to prevent denial of service attack via malicious HTTP headers [CVE-2023-24534](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2023-24534) [[GH-16788](https://github.com/hashicorp/nomad/issues/16788)]

## 1.5.2 (March 21, 2023)

BREAKING CHANGES:

* cli: nomad login no longer requires -type flag, since auth method names are globally unique. [[GH-16504](https://github.com/hashicorp/nomad/issues/16504)]

IMPROVEMENTS:

* agent: trim leading and trailing spaces when parsing `X-Nomad-Token` header [[GH-16469](https://github.com/hashicorp/nomad/issues/16469)]
* build: Update to go1.20.2 [[GH-16427](https://github.com/hashicorp/nomad/issues/16427)]
* cli: Added `-json` and `-t` flag to `namespace status` command [[GH-16442](https://github.com/hashicorp/nomad/issues/16442)]
* cli: Added `-json` and `-t` flag to `quota status` command [[GH-16485](https://github.com/hashicorp/nomad/issues/16485)]
* cli: Added `-json` and `-t` flag to `server members` command [[GH-16444](https://github.com/hashicorp/nomad/issues/16444)]
* cli: Added `-json` flag to `quota inspect` command [[GH-16478](https://github.com/hashicorp/nomad/issues/16478)]
* scheduler: remove most uses of reflection for task comparisons [[GH-16421](https://github.com/hashicorp/nomad/issues/16421)]

BUG FIXES:

* artifact: Fixed a bug where artifact downloading failed when using git-ssh [[GH-16495](https://github.com/hashicorp/nomad/issues/16495)]
* cli: nomad login no longer ignores default auth method if they are present. [[GH-16504](https://github.com/hashicorp/nomad/issues/16504)]
* client: Fixed a bug where artifact downloading failed on hardened nodes [[GH-16375](https://github.com/hashicorp/nomad/issues/16375)]
* client: Fixed a bug where clients using Consul discovery to join the cluster would get permission denied errors [[GH-16490](https://github.com/hashicorp/nomad/issues/16490)]
* client: Fixed a bug where cpuset initialization fails after Client restart [[GH-16467](https://github.com/hashicorp/nomad/issues/16467)]
* core: Fixed a bug where Dynamic Node Metadata requests could crash servers [[GH-16549](https://github.com/hashicorp/nomad/issues/16549)]
* plugin: Add missing fields to `TaskConfig` so they can be accessed by external task drivers [[GH-16434](https://github.com/hashicorp/nomad/issues/16434)]
* services: Fixed a bug where a service would be deregistered twice [[GH-16289](https://github.com/hashicorp/nomad/issues/16289)]

## 1.5.1 (March 10, 2023)

BREAKING CHANGES:

* api: job register and register requests from API clients older than version 0.12.1 will not longer emit an evaluation [[GH-16305](https://github.com/hashicorp/nomad/issues/16305)]

SECURITY:

* variables: Fixed a bug where a workload identity without any workload-associated policies was treated as a management token [CVE-2023-1299](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2023-1299) [[GH-16419](https://github.com/hashicorp/nomad/issues/16419)]
* variables: Fixed a bug where a workload-associated policy with a deny capability was ignored for the workload's own variables [CVE-2023-1296](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2023-1296) [[GH-16349](https://github.com/hashicorp/nomad/issues/16349)]

IMPROVEMENTS:

* cli: Add job prefix match to the `nomad job dispatch`, `nomad job eval`, `nomad job scale`, and `nomad job scaling-events` commands [[GH-16306](https://github.com/hashicorp/nomad/issues/16306)]
* cli: Add support for the wildcard namespace `*` to the `nomad job dispatch`, `nomad job eval`, `nomad job scale`, and `nomad job scaling-events` commands [[GH-16306](https://github.com/hashicorp/nomad/issues/16306)]
* cli: Added `-json` and `-t` flag to `alloc checks` command [[GH-16405](https://github.com/hashicorp/nomad/issues/16405)]
* env/ec2: update cpu metadata [[GH-16417](https://github.com/hashicorp/nomad/issues/16417)]

DEPRECATIONS:

* api: The `Restart()`, `Stop()`, and `Signal()` methods in the `Allocations` struct will have their signatures modified in Nomad 1.6.0 [[GH-16319](https://github.com/hashicorp/nomad/issues/16319)]
* api: The `RestartAllTasks()` method in the `Allocations` struct will be removed in Nomad 1.6.0 [[GH-16319](https://github.com/hashicorp/nomad/issues/16319)]

BUG FIXES:

* api: Fix `Allocations().Stop()` method to properly set the request `LastIndex` and `RequestTime` in the response [[GH-16319](https://github.com/hashicorp/nomad/issues/16319)]
* cli: Fixed a bug where the `-json` and `-t` flags were not respected on the `acl binding-rule info` command [[GH-16357](https://github.com/hashicorp/nomad/issues/16357)]
* client: Don't emit shutdown delay task event when the shutdown operation is configured to skip the delay [[GH-16281](https://github.com/hashicorp/nomad/issues/16281)]
* client: Fixed a bug that prevented allocations with interpolated values in Consul services from being marked as healthy [[GH-16402](https://github.com/hashicorp/nomad/issues/16402)]
* client: Fixed a bug where clients used the serf advertise address to connect to servers when using Consul auto-discovery [[GH-16217](https://github.com/hashicorp/nomad/issues/16217)]
* docker: Fixed a bug where pause containers would be erroneously removed [[GH-16352](https://github.com/hashicorp/nomad/issues/16352)]
* scheduler: Fixed a bug where allocs of system jobs with wildcard datacenters would be destructively updated [[GH-16362](https://github.com/hashicorp/nomad/issues/16362)]
* scheduler: Fixed a bug where collisions in dynamic port offerings would result in spurious plan-for-node-rejected errors [[GH-16401](https://github.com/hashicorp/nomad/issues/16401)]
* server: Fixed a bug where deregistering a job that was already garbage collected would create a new evaluation [[GH-16287](https://github.com/hashicorp/nomad/issues/16287)]
* server: Fixed a bug where node updates that produced errors from service discovery or CSI plugin updates were not logged [[GH-16287](https://github.com/hashicorp/nomad/issues/16287)]
* server: Fixed a bug where the `system reconcile summaries` command and API would not return any scheduler-related errors [[GH-16287](https://github.com/hashicorp/nomad/issues/16287)]
* service: Fixed a bug where attaching a policy to a job would prevent workload identities for the job from reading the service registration API [[GH-16316](https://github.com/hashicorp/nomad/issues/16316)]
* ui: fixed an issue where system/sysbatch jobs with wildcard datacenters (like ["dc*"]) were not showing client status charts [[GH-16274](https://github.com/hashicorp/nomad/issues/16274)]
* ui: fixed outbound link to outage recovery on error page [[GH-16365](https://github.com/hashicorp/nomad/issues/16365)]

## 1.5.0 (March 01, 2023)

FEATURES:

* **Dynamic Node Metadata**: Allow users and tasks to update Node metadata via an API [[GH-15844](https://github.com/hashicorp/nomad/issues/15844)]
* **SSO via OIDC**: Allow users to authenticate with Nomad via OIDC providers [[GH-15816](https://github.com/hashicorp/nomad/issues/15816)]

BREAKING CHANGES:

* cli: The deprecated gossip keyring commands `nomad operator keyring`, `nomad keyring`, `nomad operator keygen`, and `nomad keygen` have been removed. Use the `nomad operator gossip keyring` commands to manage the gossip keyring [[GH-16068](https://github.com/hashicorp/nomad/issues/16068)]
* config: the `datacenter` field for agent configuration no longer accepts the `*` character as part of the datacenter name [[GH-11170](https://github.com/hashicorp/nomad/issues/11170)]
* core: Ensure no leakage of evaluations for batch jobs. Prior to this change allocations and evaluations for batch jobs were never garbage collected until the batch job was explicitly stopped. The new `batch_eval_gc_threshold` server configuration controls how often they are collected. The default threshold is `24h`. [[GH-15097](https://github.com/hashicorp/nomad/issues/15097)]
* metrics: The metric `nomad.nomad.broker.total_blocked` has been renamed to `nomad.nomad.broker.total_pending` to reduce confusion with the `nomad.blocked_eval.total_blocked` metric. [[GH-15835](https://github.com/hashicorp/nomad/issues/15835)]
* artifact: Environment variables are no longer inherited by default from the Nomad client [[GH-15514](https://github.com/hashicorp/nomad/issues/15514)]
* artifact: File size and count limits are now applied by default to artifact downloads [[GH-16151](https://github.com/hashicorp/nomad/issues/16151)]

SECURITY:

* build: Update to go1.20.1 [[GH-16182](https://github.com/hashicorp/nomad/issues/16182)]

IMPROVEMENTS:

* acl: refactor ACL cache based on golang-lru/v2 [[GH-16085](https://github.com/hashicorp/nomad/issues/16085)]
* agent: Allow configurable range of Job priorities [[GH-16084](https://github.com/hashicorp/nomad/issues/16084)]
* api: improved error returned from AllocFS.Logs when response is not JSON [[GH-15558](https://github.com/hashicorp/nomad/issues/15558)]
* artifact: Provide mitigations against unbounded artifact decompression [[GH-16151](https://github.com/hashicorp/nomad/issues/16151)]
* build: Added hyper-v isolation mode for docker on Windows [[GH-15819](https://github.com/hashicorp/nomad/issues/15819)]
* build: Update to go1.20 [[GH-16029](https://github.com/hashicorp/nomad/issues/16029)]
* cli: Add `-json` and `-t` flag to `nomad acl token create` command [[GH-16055](https://github.com/hashicorp/nomad/issues/16055)]
* cli: Added `-wait` flag to `deployment status` for use with `-monitor` mode [[GH-15262](https://github.com/hashicorp/nomad/issues/15262)]
* cli: Added sprig function support for `-t` templates [[GH-9053](https://github.com/hashicorp/nomad/issues/9053)]
* cli: Added tls command to enable creating Certificate Authority and Self signed TLS certificates.
There are two sub commands `tls ca` and `tls cert` that are helpers when creating certificates. [[GH-14296](https://github.com/hashicorp/nomad/issues/14296)]
* cli: Warn when variable key includes characters that require the use of the `index` function in templates [[GH-15933](https://github.com/hashicorp/nomad/issues/15933)]
* cli: `nomad job stop` can be used to stop multiple jobs concurrently. [[GH-12582](https://github.com/hashicorp/nomad/issues/12582)]
* cli: add a nomad operator client state command [[GH-15469](https://github.com/hashicorp/nomad/issues/15469)]
* cli: multi-line `nomad version` output, add BuildDate [[GH-16216](https://github.com/hashicorp/nomad/issues/16216)]
* cli: we now recommend .nomad.hcl extension for job files, so `job init` creates example.nomad.hcl [[GH-15997](https://github.com/hashicorp/nomad/issues/15997)]
* client/fingerprint/storage: Added config options disk_total_mb and disk_free_mb to override detected disk space [[GH-15852](https://github.com/hashicorp/nomad/issues/15852)]
* client: Add option to enable hairpinMode on Nomad bridge [[GH-15961](https://github.com/hashicorp/nomad/issues/15961)]
* client: Added a TaskEvent when task shutdown is waiting on shutdown_delay [[GH-14775](https://github.com/hashicorp/nomad/issues/14775)]
* client: Log task events at INFO log level [[GH-15842](https://github.com/hashicorp/nomad/issues/15842)]
* client: added http api access for tasks via unix socket [[GH-15864](https://github.com/hashicorp/nomad/issues/15864)]
* client: detect and cleanup leaked iptables rules [[GH-15407](https://github.com/hashicorp/nomad/issues/15407)]
* client: execute artifact downloads in sandbox process [[GH-15328](https://github.com/hashicorp/nomad/issues/15328)]
* consul/connect: Adds support for proxy upstream opaque config [[GH-15761](https://github.com/hashicorp/nomad/issues/15761)]
* consul: add client configuration for grpc_ca_file [[GH-15701](https://github.com/hashicorp/nomad/issues/15701)]
* core: Eliminate deprecated practice of seeding rand package [[GH-16074](https://github.com/hashicorp/nomad/issues/16074)]
* core: Non-client nodes will now skip loading plugins [[GH-16111](https://github.com/hashicorp/nomad/issues/16111)]
* csi: Added server configuration for `csi_volume_claim_gc_interval` [[GH-16195](https://github.com/hashicorp/nomad/issues/16195)]
* deps: Update github.com/containerd/containerd from 1.6.6 to 1.6.12 [[GH-15726](https://github.com/hashicorp/nomad/issues/15726)]
* deps: Update github.com/docker/docker from 20.10.21+incompatible to 20.10.23+incompatible [[GH-15848](https://github.com/hashicorp/nomad/issues/15848)]
* deps: Update github.com/fsouza/go-dockerclient from 1.8.2 to 1.9.0 [[GH-14898](https://github.com/hashicorp/nomad/issues/14898)]
* deps: Update google.golang.org/grpc from 1.48.0 to 1.50.1 [[GH-14897](https://github.com/hashicorp/nomad/issues/14897)]
* deps: Update google.golang.org/grpc to v1.51.0 [[GH-15402](https://github.com/hashicorp/nomad/issues/15402)]
* docs: link to an envoy troubleshooting doc when envoy bootstrap fails [[GH-15908](https://github.com/hashicorp/nomad/issues/15908)]
* env/ec2: update cpu metadata [[GH-15770](https://github.com/hashicorp/nomad/issues/15770)]
* fingerprint: Detect CNI plugins and set versions as node attributes [[GH-15452](https://github.com/hashicorp/nomad/issues/15452)]
* identity: Add identity jobspec block for exposing workload identity to tasks [[GH-15755](https://github.com/hashicorp/nomad/issues/15755)]
* identity: Allow workloads to use RPCs associated with HTTP API [[GH-15870](https://github.com/hashicorp/nomad/issues/15870)]
* jobspec: the `datacenters` field now accepts wildcards [[GH-11170](https://github.com/hashicorp/nomad/issues/11170)]
* metrics: Added metrics for rate of RPC requests [[GH-15876](https://github.com/hashicorp/nomad/issues/15876)]
* scheduler: allow using device IDs in `affinity` and `constraint` [[GH-15455](https://github.com/hashicorp/nomad/issues/15455)]
* server: Added raft snapshot arguments to server config [[GH-15522](https://github.com/hashicorp/nomad/issues/15522)]
* server: Certain raft configuration elements can now be reloaded without restarting the server [[GH-15522](https://github.com/hashicorp/nomad/issues/15522)]
* services: Set Nomad's User-Agent by default on HTTP checks in Nomad services [[GH-16248](https://github.com/hashicorp/nomad/issues/16248)]
* ui, cli: Adds Job Templates to the "Run Job" Web UI and makes them accessible via new flags on nomad job init [[GH-15746](https://github.com/hashicorp/nomad/issues/15746)]
* ui: Add a button for expanding the Task sidebar to full width [[GH-15735](https://github.com/hashicorp/nomad/issues/15735)]
* ui: Added a Policy Editor interface for management tokens [[GH-13976](https://github.com/hashicorp/nomad/issues/13976)]
* ui: Added a ui.label block to agent config, letting operators set a visual label and color for their Nomad instance [[GH-16006](https://github.com/hashicorp/nomad/issues/16006)]
* ui: Made task rows in Allocation tables look more aligned with their parent [[GH-15363](https://github.com/hashicorp/nomad/issues/15363)]
* ui: Show events alongside logs in the Task sidebar [[GH-15733](https://github.com/hashicorp/nomad/issues/15733)]
* ui: The web UI now provides a Token Management interface for management users on policy pages [[GH-15435](https://github.com/hashicorp/nomad/issues/15435)]
* ui: The web UI will now show canary_tags of services anyplace we would normally show tags. [[GH-15458](https://github.com/hashicorp/nomad/issues/15458)]
* ui: Warn when variable key includes characters that require the use of the `index` function in templates [[GH-15933](https://github.com/hashicorp/nomad/issues/15933)]
* ui: give users a notification if their token is going to expire within the next 10 minutes [[GH-15091](https://github.com/hashicorp/nomad/issues/15091)]
* ui: redirect users to Sign In should their tokens ever come back expired or not-found [[GH-15073](https://github.com/hashicorp/nomad/issues/15073)]
* users: Added a cache for OS user lookups [[GH-16100](https://github.com/hashicorp/nomad/issues/16100)]
* variables: Increased maximum size to 64KiB [[GH-15983](https://github.com/hashicorp/nomad/issues/15983)]
* vault: configure Nomad User-Agent on vault clients [[GH-15745](https://github.com/hashicorp/nomad/issues/15745)]
* volumes: Allow `per_alloc` to be used with host_volumes [[GH-15780](https://github.com/hashicorp/nomad/issues/15780)]

DEPRECATIONS:

* api: Deprecated ErrVariableNotFound in favor of ErrVariablePathNotFound to correctly represent an error type [[GH-16237](https://github.com/hashicorp/nomad/issues/16237)]
* api: Deprecated Variables.GetItems in favor of Variables.GetVariableItems to avoid returning a pointer to a map [[GH-16237](https://github.com/hashicorp/nomad/issues/16237)]
* api: The connect `ConsulExposeConfig.Path` field is deprecated in favor of `ConsulExposeConfig.Paths` [[GH-15541](https://github.com/hashicorp/nomad/issues/15541)]
* api: The connect `ConsulProxy.ExposeConfig` field is deprecated in favor of `ConsulProxy.Expose` [[GH-15541](https://github.com/hashicorp/nomad/issues/15541)]

BUG FIXES:

* acl: Fixed a bug in token creation which failed to parse expiration TTLs correctly [[GH-15999](https://github.com/hashicorp/nomad/issues/15999)]
* acl: Fixed a bug where creating/updating a policy which was invalid would return a 404 status code, not a 400 [[GH-16000](https://github.com/hashicorp/nomad/issues/16000)]
* agent: Make agent syslog log level follow log_level config [[GH-15625](https://github.com/hashicorp/nomad/issues/15625)]
* api: Added missing node states to NodeStatus constants [[GH-16166](https://github.com/hashicorp/nomad/issues/16166)]
* api: Fix stale querystring parameter value as boolean [[GH-15605](https://github.com/hashicorp/nomad/issues/15605)]
* api: Fixed a bug where Variables.GetItems would panic if variable did not exist [[GH-16237](https://github.com/hashicorp/nomad/issues/16237)]
* api: Fixed a bug where exposeConfig field was not provided correctly when getting the jobs via the API [[GH-15541](https://github.com/hashicorp/nomad/issues/15541)]
* api: Fixed a nil pointer dereference when periodic jobs are missing their periodic spec [[GH-13845](https://github.com/hashicorp/nomad/issues/13845)]
* cgutil: handle panic coming from runc helper method [[GH-16180](https://github.com/hashicorp/nomad/issues/16180)]
* check: Add support for sending custom host header [[GH-15337](https://github.com/hashicorp/nomad/issues/15337)]
* cli: Fix unbolded header `Device Group Attributes` [[GH-16138](https://github.com/hashicorp/nomad/issues/16138)]
* cli: Fixed a bug where `nomad fmt -check` would overwrite the file being checked [[GH-16174](https://github.com/hashicorp/nomad/issues/16174)]
* cli: Fixed a bug where plans for periodic jobs would return exit code 1 when the job was already register [[GH-14492](https://github.com/hashicorp/nomad/issues/14492)]
* cli: Fixed a panic in `deployment status` when rollback deployments are slow to appear [[GH-16011](https://github.com/hashicorp/nomad/issues/16011)]
* cli: `var put`: when second arg is an @-reference, check extension for format [[GH-16181](https://github.com/hashicorp/nomad/issues/16181)]
* cli: corrected typos in ACL role create/delete CLI commands [[GH-15382](https://github.com/hashicorp/nomad/issues/15382)]
* cli: fix nomad fmt -check flag not returning error code [[GH-15797](https://github.com/hashicorp/nomad/issues/15797)]
* client: Fixed a bug where allocation cleanup hooks would not run [[GH-15477](https://github.com/hashicorp/nomad/issues/15477)]
* connect: ingress http/2/grpc listeners may exclude hosts [[GH-15749](https://github.com/hashicorp/nomad/issues/15749)]
* consul: Fixed a bug where acceptable service identity on Consul token was not accepted [[GH-15928](https://github.com/hashicorp/nomad/issues/15928)]
* consul: Fixed a bug where consul token was not respected when reverting a job [[GH-15996](https://github.com/hashicorp/nomad/issues/15996)]
* consul: Fixed a bug where services would continuously re-register when using ipv6 [[GH-15411](https://github.com/hashicorp/nomad/issues/15411)]
* consul: correctly interpret missing consul checks as unhealthy [[GH-15822](https://github.com/hashicorp/nomad/issues/15822)]
* core: enforce strict ordering that node status updates are recorded after allocation updates for reconnecting clients [[GH-15808](https://github.com/hashicorp/nomad/issues/15808)]
* csi: Fixed a bug where a crashing plugin could panic the Nomad client [[GH-15518](https://github.com/hashicorp/nomad/issues/15518)]
* csi: Fixed a bug where secrets that include '=' were incorrectly rejected [[GH-15670](https://github.com/hashicorp/nomad/issues/15670)]
* csi: Fixed a bug where volumes in non-default namespaces could not be scheduled for system or sysbatch jobs [[GH-15372](https://github.com/hashicorp/nomad/issues/15372)]
* csi: Fixed potential state store corruption when garbage collecting CSI volume claims or checking whether it's safe to force-deregister a volume [[GH-16256](https://github.com/hashicorp/nomad/issues/16256)]
* docker: Fixed a bug where images referenced by multiple tags would not be GC'd [[GH-15962](https://github.com/hashicorp/nomad/issues/15962)]
* docker: Fixed a bug where infra_image did not get alloc_id label [[GH-15898](https://github.com/hashicorp/nomad/issues/15898)]
* docker: configure restart policy for bridge network pause container [[GH-15732](https://github.com/hashicorp/nomad/issues/15732)]
* docker: disable driver when running as non-root on cgv2 hosts [[GH-7794](https://github.com/hashicorp/nomad/issues/7794)]
* eval broker: Fixed a bug where the cancelable eval reaper used an incorrect lock when getting the set of cancelable evals from the broker [[GH-16112](https://github.com/hashicorp/nomad/issues/16112)]
* event stream: Fixed a bug where undefined ACL policies on the request's ACL would result in incorrect authentication errors [[GH-15495](https://github.com/hashicorp/nomad/issues/15495)]
* fix: Add the missing option propagation_mode for volume_mount [[GH-15626](https://github.com/hashicorp/nomad/issues/15626)]
* parser: Fixed a panic in the job spec parser when a variable validation block was missing its condition [[GH-16018](https://github.com/hashicorp/nomad/issues/16018)]
* scheduler (Enterprise): Fixed a bug that prevented new allocations from multiregion jobs to be placed in situations where other regions are not involved, such as node updates. [[GH-15325](https://github.com/hashicorp/nomad/issues/15325)]
* server: Fixed a bug where rejoin_after_leave config was not being respected [[GH-15552](https://github.com/hashicorp/nomad/issues/15552)]
* services: Fixed a bug where check_restart on nomad services on tasks failed with incorrect CheckIDs [[GH-16240](https://github.com/hashicorp/nomad/issues/16240)]
* services: Fixed a bug where services would fail to register if task initially fails [[GH-15862](https://github.com/hashicorp/nomad/issues/15862)]
* template: Fixed a bug that caused the chage script to fail to run [[GH-15915](https://github.com/hashicorp/nomad/issues/15915)]
* template: Fixed a bug where the template runner's Nomad token would be erased by in-place updates to a task [[GH-16266](https://github.com/hashicorp/nomad/issues/16266)]
* ui: Fix allocation memory chart to display the same value as the CLI [[GH-15909](https://github.com/hashicorp/nomad/issues/15909)]
* ui: Fix navigation to pages for jobs that are not in the default namespace [[GH-15906](https://github.com/hashicorp/nomad/issues/15906)]
* ui: Fixed a bug where the exec window would not maintain namespace upon refresh [[GH-15454](https://github.com/hashicorp/nomad/issues/15454)]
* ui: Scale down logger height in the UI when the sidebar container also has task events [[GH-15759](https://github.com/hashicorp/nomad/issues/15759)]
* volumes: Fixed a bug where `per_alloc` was allowed for volume blocks on system and sysbatch jobs, which do not have an allocation index [[GH-16030](https://github.com/hashicorp/nomad/issues/16030)]

## 1.4.10 (May 19, 2023)

IMPROVEMENTS:

* core: Prevent `task.kill_timeout` being greater than `update.progress_deadline` [[GH-16761](https://github.com/hashicorp/nomad/issues/16761)]

BUG FIXES:

* bug: Corrected status description and modification time for canceled evaluations [[GH-17071](https://github.com/hashicorp/nomad/issues/17071)]
* client: Fixed a bug where restarting a terminal allocation turns it into a zombie where allocation and task hooks will run unexpectedly [[GH-17175](https://github.com/hashicorp/nomad/issues/17175)]
* client: clean up resources upon failure to restore task during client restart [[GH-17104](https://github.com/hashicorp/nomad/issues/17104)]
* scale: Fixed a bug where evals could be created with the wrong type [[GH-17092](https://github.com/hashicorp/nomad/issues/17092)]
* scheduler: Fixed a bug where implicit `spread` targets were treated as separate targets for scoring [[GH-17195](https://github.com/hashicorp/nomad/issues/17195)]
* scheduler: Fixed a bug where scores for spread scheduling could be -Inf [[GH-17198](https://github.com/hashicorp/nomad/issues/17198)]

## 1.4.9 (May 02, 2023)

IMPROVEMENTS:

* build: Update from Go 1.20.3 to Go 1.20.4 [[GH-17056](https://github.com/hashicorp/nomad/issues/17056)]
* dependency: update runc to 1.1.5 [[GH-16712](https://github.com/hashicorp/nomad/issues/16712)]

BUG FIXES:

* api: Fixed filtering on maps with missing keys [[GH-16991](https://github.com/hashicorp/nomad/issues/16991)]
* build: Linux packages now have vendor label and set the default label to HashiCorp. This fix is implemented for any future releases, but will not be updated for historical releases [[GH-16071](https://github.com/hashicorp/nomad/issues/16071)]
* client: Fix CNI plugin version fingerprint when output includes protocol version [[GH-16776](https://github.com/hashicorp/nomad/issues/16776)]
* client: Fix address for ports in IPv6 networks [[GH-16723](https://github.com/hashicorp/nomad/issues/16723)]
* client: Fixed a bug where restarting proxy sidecar tasks failed [[GH-16815](https://github.com/hashicorp/nomad/issues/16815)]
* client: Prevent a panic when an allocation has a legacy task-level bridge network and uses a driver that does not create a network namespace [[GH-16921](https://github.com/hashicorp/nomad/issues/16921)]
* core: the deployment's list endpoint now supports look up by prefix using the wildcard for namespace [[GH-16792](https://github.com/hashicorp/nomad/issues/16792)]
* csi: gracefully recover tasks that use csi node plugins [[GH-16809](https://github.com/hashicorp/nomad/issues/16809)]
* docker: Fixed a bug where plugin config values were ignored [[GH-16713](https://github.com/hashicorp/nomad/issues/16713)]
* drain: Fixed a bug where drains would complete based on the server status and not the client status of an allocation [[GH-14348](https://github.com/hashicorp/nomad/issues/14348)]
* driver/exec: Fixed a bug where `cap_drop` and `cap_add` would not expand capabilities [[GH-16643](https://github.com/hashicorp/nomad/issues/16643)]
* scale: Do not allow scale requests for jobs of type system [[GH-16969](https://github.com/hashicorp/nomad/issues/16969)]
* scheduler: Fix reconciliation of reconnecting allocs when the replacement allocations are not running [[GH-16609](https://github.com/hashicorp/nomad/issues/16609)]
* scheduler: honor false value for distinct_hosts constraint [[GH-16907](https://github.com/hashicorp/nomad/issues/16907)]
* server: Added verification of cron jobs already running before forcing new evals right after leader change [[GH-16583](https://github.com/hashicorp/nomad/issues/16583)]
* services: Fixed a bug preventing group service deregistrations after alloc restarts [[GH-16905](https://github.com/hashicorp/nomad/issues/16905)]

## 1.4.8 (April 04, 2023)

SECURITY:

* build: update to Go 1.20.3 to prevent denial of service attack via malicious HTTP headers [CVE-2023-24534](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2023-24534) [[GH-16788](https://github.com/hashicorp/nomad/issues/16788)]

## 1.4.7 (March 21, 2023)

IMPROVEMENTS:

* build: Update to go1.20.2 [[GH-16427](https://github.com/hashicorp/nomad/issues/16427)]

BUG FIXES:

* client: Fixed a bug where clients using Consul discovery to join the cluster would get permission denied errors [[GH-16490](https://github.com/hashicorp/nomad/issues/16490)]
* client: Fixed a bug where cpuset initialization fails after Client restart [[GH-16467](https://github.com/hashicorp/nomad/issues/16467)]
* plugin: Add missing fields to `TaskConfig` so they can be accessed by external task drivers [[GH-16434](https://github.com/hashicorp/nomad/issues/16434)]
* services: Fixed a bug where a service would be deregistered twice [[GH-16289](https://github.com/hashicorp/nomad/issues/16289)]

## 1.4.6 (March 10, 2023)

SECURITY:

* variables: Fixed a bug where a workload-associated policy with a deny capability was ignored for the workload's own variables [CVE-2023-1296](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2023-1296) [[GH-16349](https://github.com/hashicorp/nomad/issues/16349)]

IMPROVEMENTS:

* env/ec2: update cpu metadata [[GH-16417](https://github.com/hashicorp/nomad/issues/16417)]

BUG FIXES:

* client: Fixed a bug that prevented allocations with interpolated values in Consul services from being marked as healthy [[GH-16402](https://github.com/hashicorp/nomad/issues/16402)]
* client: Fixed a bug where clients used the serf advertise address to connect to servers when using Consul auto-discovery [[GH-16217](https://github.com/hashicorp/nomad/issues/16217)]
* docker: Fixed a bug where pause containers would be erroneously removed [[GH-16352](https://github.com/hashicorp/nomad/issues/16352)]
* scheduler: Fixed a bug where collisions in dynamic port offerings would result in spurious plan-for-node-rejected errors [[GH-16401](https://github.com/hashicorp/nomad/issues/16401)]
* server: Fixed a bug where deregistering a job that was already garbage collected would create a new evaluation [[GH-16287](https://github.com/hashicorp/nomad/issues/16287)]
* server: Fixed a bug where node updates that produced errors from service discovery or CSI plugin updates were not logged [[GH-16287](https://github.com/hashicorp/nomad/issues/16287)]
* server: Fixed a bug where the `system reconcile summaries` command and API would not return any scheduler-related errors [[GH-16287](https://github.com/hashicorp/nomad/issues/16287)]

## 1.4.5 (March 01, 2023)

BREAKING CHANGES:

* core: Ensure no leakage of evaluations for batch jobs. Prior to this change allocations and evaluations for batch jobs were never garbage collected until the batch job was explicitly stopped. The new `batch_eval_gc_threshold` server configuration controls how often they are collected. The default threshold is `24h`. [[GH-15097](https://github.com/hashicorp/nomad/issues/15097)]

IMPROVEMENTS:

* api: improved error returned from AllocFS.Logs when response is not JSON [[GH-15558](https://github.com/hashicorp/nomad/issues/15558)]
* cli: Added `-wait` flag to `deployment status` for use with `-monitor` mode [[GH-15262](https://github.com/hashicorp/nomad/issues/15262)]
* cli: Added tls command to enable creating Certificate Authority and Self signed TLS certificates.
  There are two sub commands `tls ca` and `tls cert` that are helpers when creating certificates. [[GH-14296](https://github.com/hashicorp/nomad/issues/14296)]
* client: detect and cleanup leaked iptables rules [[GH-15407](https://github.com/hashicorp/nomad/issues/15407)]
* consul: add client configuration for grpc_ca_file [[GH-15701](https://github.com/hashicorp/nomad/issues/15701)]
* deps: Update google.golang.org/grpc to v1.51.0 [[GH-15402](https://github.com/hashicorp/nomad/issues/15402)]
* docs: link to an envoy troubleshooting doc when envoy bootstrap fails [[GH-15908](https://github.com/hashicorp/nomad/issues/15908)]
* env/ec2: update cpu metadata [[GH-15770](https://github.com/hashicorp/nomad/issues/15770)]
* fingerprint: Detect CNI plugins and set versions as node attributes [[GH-15452](https://github.com/hashicorp/nomad/issues/15452)]
* scheduler: allow using device IDs in `affinity` and `constraint` [[GH-15455](https://github.com/hashicorp/nomad/issues/15455)]
* ui: Add a button for expanding the Task sidebar to full width [[GH-15735](https://github.com/hashicorp/nomad/issues/15735)]
* ui: Made task rows in Allocation tables look more aligned with their parent [[GH-15363](https://github.com/hashicorp/nomad/issues/15363)]
* ui: Show events alongside logs in the Task sidebar [[GH-15733](https://github.com/hashicorp/nomad/issues/15733)]
* ui: The web UI will now show canary_tags of services anyplace we would normally show tags. [[GH-15458](https://github.com/hashicorp/nomad/issues/15458)]

DEPRECATIONS:

* api: The connect `ConsulExposeConfig.Path` field is deprecated in favor of `ConsulExposeConfig.Paths` [[GH-15541](https://github.com/hashicorp/nomad/issues/15541)]
* api: The connect `ConsulProxy.ExposeConfig` field is deprecated in favor of `ConsulProxy.Expose` [[GH-15541](https://github.com/hashicorp/nomad/issues/15541)]

BUG FIXES:

* acl: Fixed a bug in token creation which failed to parse expiration TTLs correctly [[GH-15999](https://github.com/hashicorp/nomad/issues/15999)]
* acl: Fixed a bug where creating/updating a policy which was invalid would return a 404 status code, not a 400 [[GH-16000](https://github.com/hashicorp/nomad/issues/16000)]
* agent: Make agent syslog log level follow log_level config [[GH-15625](https://github.com/hashicorp/nomad/issues/15625)]
* api: Added missing node states to NodeStatus constants [[GH-16166](https://github.com/hashicorp/nomad/issues/16166)]
* api: Fix stale querystring parameter value as boolean [[GH-15605](https://github.com/hashicorp/nomad/issues/15605)]
* api: Fixed a bug where exposeConfig field was not provided correctly when getting the jobs via the API [[GH-15541](https://github.com/hashicorp/nomad/issues/15541)]
* api: Fixed a nil pointer dereference when periodic jobs are missing their periodic spec [[GH-13845](https://github.com/hashicorp/nomad/issues/13845)]
* cgutil: handle panic coming from runc helper method [[GH-16180](https://github.com/hashicorp/nomad/issues/16180)]
* check: Add support for sending custom host header [[GH-15337](https://github.com/hashicorp/nomad/issues/15337)]
* cli: Fixed a bug where `nomad fmt -check` would overwrite the file being checked [[GH-16174](https://github.com/hashicorp/nomad/issues/16174)]
* cli: Fixed a panic in `deployment status` when rollback deployments are slow to appear [[GH-16011](https://github.com/hashicorp/nomad/issues/16011)]
* cli: corrected typos in ACL role create/delete CLI commands [[GH-15382](https://github.com/hashicorp/nomad/issues/15382)]
* cli: fix nomad fmt -check flag not returning error code [[GH-15797](https://github.com/hashicorp/nomad/issues/15797)]
* client: Fixed a bug where allocation cleanup hooks would not run [[GH-15477](https://github.com/hashicorp/nomad/issues/15477)]
* connect: ingress http/2/grpc listeners may exclude hosts [[GH-15749](https://github.com/hashicorp/nomad/issues/15749)]
* consul: Fixed a bug where acceptable service identity on Consul token was not accepted [[GH-15928](https://github.com/hashicorp/nomad/issues/15928)]
* consul: Fixed a bug where consul token was not respected when reverting a job [[GH-15996](https://github.com/hashicorp/nomad/issues/15996)]
* consul: Fixed a bug where services would continuously re-register when using ipv6 [[GH-15411](https://github.com/hashicorp/nomad/issues/15411)]
* consul: correctly interpret missing consul checks as unhealthy [[GH-15822](https://github.com/hashicorp/nomad/issues/15822)]
* core: enforce strict ordering that node status updates are recorded after allocation updates for reconnecting clients [[GH-15808](https://github.com/hashicorp/nomad/issues/15808)]
* csi: Fixed a bug where a crashing plugin could panic the Nomad client [[GH-15518](https://github.com/hashicorp/nomad/issues/15518)]
* csi: Fixed a bug where secrets that include '=' were incorrectly rejected [[GH-15670](https://github.com/hashicorp/nomad/issues/15670)]
* csi: Fixed a bug where volumes in non-default namespaces could not be scheduled for system or sysbatch jobs [[GH-15372](https://github.com/hashicorp/nomad/issues/15372)]
* csi: Fixed potential state store corruption when garbage collecting CSI volume claims or checking whether it's safe to force-deregister a volume [[GH-16256](https://github.com/hashicorp/nomad/issues/16256)]
* docker: Fixed a bug where images referenced by multiple tags would not be GC'd [[GH-15962](https://github.com/hashicorp/nomad/issues/15962)]
* docker: Fixed a bug where infra_image did not get alloc_id label [[GH-15898](https://github.com/hashicorp/nomad/issues/15898)]
* docker: configure restart policy for bridge network pause container [[GH-15732](https://github.com/hashicorp/nomad/issues/15732)]
* eval broker: Fixed a bug where the cancelable eval reaper used an incorrect lock when getting the set of cancelable evals from the broker [[GH-16112](https://github.com/hashicorp/nomad/issues/16112)]
* event stream: Fixed a bug where undefined ACL policies on the request's ACL would result in incorrect authentication errors [[GH-15495](https://github.com/hashicorp/nomad/issues/15495)]
* fix: Add the missing option propagation_mode for volume_mount [[GH-15626](https://github.com/hashicorp/nomad/issues/15626)]
* parser: Fixed a panic in the job spec parser when a variable validation block was missing its condition [[GH-16018](https://github.com/hashicorp/nomad/issues/16018)]
* scheduler (Enterprise): Fixed a bug that prevented new allocations from multiregion jobs to be placed in situations where other regions are not involved, such as node updates. [[GH-15325](https://github.com/hashicorp/nomad/issues/15325)]
* services: Fixed a bug where check_restart on nomad services on tasks failed with incorrect CheckIDs [[GH-16240](https://github.com/hashicorp/nomad/issues/16240)]
* template: Fixed a bug that caused the chage script to fail to run [[GH-15915](https://github.com/hashicorp/nomad/issues/15915)]
* template: Fixed a bug where the template runner's Nomad token would be erased by in-place updates to a task [[GH-16266](https://github.com/hashicorp/nomad/issues/16266)]
* ui: Fix allocation memory chart to display the same value as the CLI [[GH-15909](https://github.com/hashicorp/nomad/issues/15909)]
* ui: Fix navigation to pages for jobs that are not in the default namespace [[GH-15906](https://github.com/hashicorp/nomad/issues/15906)]
* ui: Fixed a bug where the exec window would not maintain namespace upon refresh [[GH-15454](https://github.com/hashicorp/nomad/issues/15454)]
* ui: Scale down logger height in the UI when the sidebar container also has task events [[GH-15759](https://github.com/hashicorp/nomad/issues/15759)]
* volumes: Fixed a bug where `per_alloc` was allowed for volume blocks on system and sysbatch jobs, which do not have an allocation index [[GH-16030](https://github.com/hashicorp/nomad/issues/16030)]

## 1.4.4 (February 14, 2023)

SECURITY:

* artifact: Provide mitigations against unbounded artifact decompression [[GH-16126](https://github.com/hashicorp/nomad/issues/16126)]
* build: Update to go1.20.1 [[GH-16182](https://github.com/hashicorp/nomad/issues/16182)]

## 1.4.3 (November 21, 2022)

IMPROVEMENTS:

* api: Added an API for counting evaluations that match a filter [[GH-15147](https://github.com/hashicorp/nomad/issues/15147)]
* cli: Improved performance of eval delete with large filter sets [[GH-15117](https://github.com/hashicorp/nomad/issues/15117)]
* consul: add trace logging around service registrations [[GH-6115](https://github.com/hashicorp/nomad/issues/6115)]
* deps: Updated github.com/aws/aws-sdk-go from 1.44.84 to 1.44.126 [[GH-15081](https://github.com/hashicorp/nomad/issues/15081)]
* deps: Updated github.com/docker/cli from 20.10.18+incompatible to 20.10.21+incompatible [[GH-15078](https://github.com/hashicorp/nomad/issues/15078)]
* exec: Allow running commands from mounted host volumes [[GH-14851](https://github.com/hashicorp/nomad/issues/14851)]
* scheduler: when multiple evaluations are pending for the same job, evaluate the latest and cancel the intermediaries on success [[GH-14621](https://github.com/hashicorp/nomad/issues/14621)]
* server: Add a git `revision` tag to the serf tags gossiped between servers. [[GH-9159](https://github.com/hashicorp/nomad/issues/9159)]
* template: Expose per-template configuration for `error_on_missing_key`. This allows jobspec authors to specify that a
template should fail if it references a struct or map key that does not exist. The default value is false and should be
fully backward compatible. [[GH-14002](https://github.com/hashicorp/nomad/issues/14002)]
* ui: Adds a "Pack" tag and logo on the jobs list index when appropriate [[GH-14833](https://github.com/hashicorp/nomad/issues/14833)]
* ui: add consul connect service upstream and on-update info to the service sidebar [[GH-15324](https://github.com/hashicorp/nomad/issues/15324)]
* ui: allow users to upload files by click or drag in the web ui [[GH-14747](https://github.com/hashicorp/nomad/issues/14747)]

BUG FIXES:

* api: Ensure all request body decode errors return a 400 status code [[GH-15252](https://github.com/hashicorp/nomad/issues/15252)]
* autopilot: Fixed a bug where autopilot would try to fetch raft stats from other regions [[GH-15290](https://github.com/hashicorp/nomad/issues/15290)]
* cleanup: fixed missing timer.Reset for plan queue stat emitter [[GH-15134](https://github.com/hashicorp/nomad/issues/15134)]
* client: Fixed a bug where tasks would restart without waiting for interval [[GH-15215](https://github.com/hashicorp/nomad/issues/15215)]
* client: fixed a bug where non-`docker` tasks with network isolation would leak network namespaces and iptables rules if the client was restarted while they were running [[GH-15214](https://github.com/hashicorp/nomad/issues/15214)]
* client: prevent allocations from failing on client reconnect by retrying RPC requests when no servers are available yet [[GH-15140](https://github.com/hashicorp/nomad/issues/15140)]
* csi: Fixed race condition that can cause a panic when volume is garbage collected [[GH-15101](https://github.com/hashicorp/nomad/issues/15101)]
* device: Fixed a bug where device plugins would not fingerprint on startup [[GH-15125](https://github.com/hashicorp/nomad/issues/15125)]
* drivers: Fixed a bug where one goroutine was leaked per task [[GH-15180](https://github.com/hashicorp/nomad/issues/15180)]
* drivers: pass missing `propagation_mode` configuration for volume mounts to external plugins [[GH-15096](https://github.com/hashicorp/nomad/issues/15096)]
* event_stream: fixed a bug where dynamic port values would fail to serialize in the event stream [[GH-12916](https://github.com/hashicorp/nomad/issues/12916)]
* fingerprint: Ensure Nomad can correctly fingerprint Consul gRPC where the Consul agent is running v1.14.0 or greater [[GH-15309](https://github.com/hashicorp/nomad/issues/15309)]
* keyring: Fixed a bug where a missing key would prevent any further replication. [[GH-15092](https://github.com/hashicorp/nomad/issues/15092)]
* keyring: Fixed a bug where replication would stop after snapshot restores [[GH-15227](https://github.com/hashicorp/nomad/issues/15227)]
* keyring: Re-enabled keyring garbage collection after fixing a bug where keys would be garbage collected even if they were used to sign a live allocation's workload identity. [[GH-15092](https://github.com/hashicorp/nomad/issues/15092)]
* scheduler: Fixed a bug that prevented disconnected allocations to be updated after they reconnect. [[GH-15068](https://github.com/hashicorp/nomad/issues/15068)]
* scheduler: Prevent unnecessary placements when disconnected allocations reconnect. [[GH-15068](https://github.com/hashicorp/nomad/issues/15068)]
* template: Fixed a bug where template could cause agent panic on startup [[GH-15192](https://github.com/hashicorp/nomad/issues/15192)]
* ui: Fixed a bug where the task log sidebar would close and re-open if the parent job state changed [[GH-15146](https://github.com/hashicorp/nomad/issues/15146)]
* variables: Fixed a bug where a long-running rekey could hit the nack timeout [[GH-15102](https://github.com/hashicorp/nomad/issues/15102)]
* wi: Fixed a bug where clients running pre-1.4.0 allocations would erase the token used to query service registrations after upgrade [[GH-15121](https://github.com/hashicorp/nomad/issues/15121)]

## 1.4.2 (October 26, 2022)

SECURITY:

* event stream: Fixed a bug where ACL token expiration was not checked when emitting events [[GH-15013](https://github.com/hashicorp/nomad/issues/15013)]
* variables: Fixed a bug where non-sensitive variable metadata (paths and raft indexes) was exposed via the template `nomadVarList` function to other jobs in the same namespace. [[GH-15012](https://github.com/hashicorp/nomad/issues/15012)]

IMPROVEMENTS:

* cli: Added `-id-prefix-template` option to `nomad job dispatch` [[GH-14631](https://github.com/hashicorp/nomad/issues/14631)]
* cli: add nomad fmt to the CLI [[GH-14779](https://github.com/hashicorp/nomad/issues/14779)]
* deps: update go-memdb for goroutine leak fix [[GH-14983](https://github.com/hashicorp/nomad/issues/14983)]
* docker: improve memory usage for docker_logger [[GH-14875](https://github.com/hashicorp/nomad/issues/14875)]
* event stream: Added ACL role topic with create and delete types [[GH-14923](https://github.com/hashicorp/nomad/issues/14923)]
* scheduler: Allow jobs not requiring network resources even when no network is fingerprinted [[GH-14300](https://github.com/hashicorp/nomad/issues/14300)]
* ui: adds searching and filtering to the topology page [[GH-14913](https://github.com/hashicorp/nomad/issues/14913)]

BUG FIXES:

* acl: Callers should be able to read policies linked via roles to the token used [[GH-14982](https://github.com/hashicorp/nomad/issues/14982)]
* acl: Ensure all federated servers meet v.1.4.0 minimum before ACL roles can be written [[GH-14908](https://github.com/hashicorp/nomad/issues/14908)]
* acl: Fixed a bug where Nomad version checking for one-time tokens was enforced across regions [[GH-14912](https://github.com/hashicorp/nomad/issues/14912)]
* cli: prevent a panic when the Nomad API returns an error while collecting a debug bundle [[GH-14992](https://github.com/hashicorp/nomad/issues/14992)]
* client: Check ACL token expiry when resolving token within ACL cache [[GH-14922](https://github.com/hashicorp/nomad/issues/14922)]
* client: Fixed a bug where Nomad could not detect cores on recent RHEL systems [[GH-15027](https://github.com/hashicorp/nomad/issues/15027)]
* client: Fixed a bug where network fingerprinters were not reloaded when the client configuration was reloaded with SIGHUP [[GH-14615](https://github.com/hashicorp/nomad/issues/14615)]
* client: Resolve ACL roles within client ACL cache [[GH-14922](https://github.com/hashicorp/nomad/issues/14922)]
* consul: Fixed a bug where services continuously re-registered [[GH-14917](https://github.com/hashicorp/nomad/issues/14917)]
* consul: atomically register checks on initial service registration [[GH-14944](https://github.com/hashicorp/nomad/issues/14944)]
* deps: Update hashicorp/consul-template to 90370e07bf621811826b803fb633dadbfb4cf287; fixes template rerendering issues when only user or group set [[GH-15045](https://github.com/hashicorp/nomad/issues/15045)]
* deps: Update hashicorp/raft to v1.3.11; fixes unstable leadership on server removal [[GH-15021](https://github.com/hashicorp/nomad/issues/15021)]
* event stream: Check ACL token expiry when resolving tokens [[GH-14923](https://github.com/hashicorp/nomad/issues/14923)]
* event stream: Resolve ACL roles within ACL tokens [[GH-14923](https://github.com/hashicorp/nomad/issues/14923)]
* keyring: Fixed a bug where `nomad system gc` forced a root keyring rotation. [[GH-15009](https://github.com/hashicorp/nomad/issues/15009)]
* keyring: Fixed a bug where if a key is rotated immediately following a leader election, plans that are in-flight may get signed before the new leader has the key. Allow for a short timeout-and-retry to avoid rejecting plans. [[GH-14987](https://github.com/hashicorp/nomad/issues/14987)]
* keyring: Fixed a bug where keyring initialization is blocked by un-upgraded federated regions [[GH-14901](https://github.com/hashicorp/nomad/issues/14901)]
* keyring: Fixed a bug where root keyring garbage collection configuration values were not respected. [[GH-15009](https://github.com/hashicorp/nomad/issues/15009)]
* keyring: Fixed a bug where root keyring initialization could occur before the raft FSM on the leader was verified to be up-to-date. [[GH-14987](https://github.com/hashicorp/nomad/issues/14987)]
* keyring: Fixed a bug where root keyring replication could make incorrectly stale queries and exit early if those queries did not return the expected key. [[GH-14987](https://github.com/hashicorp/nomad/issues/14987)]
* keyring: Fixed a bug where the root keyring replicator's rate limiting would be skipped if the keyring replication exceeded the burst rate. [[GH-14987](https://github.com/hashicorp/nomad/issues/14987)]
* keyring: Removed root key garbage collection to avoid orphaned workload identities [[GH-15034](https://github.com/hashicorp/nomad/issues/15034)]
* nomad native service discovery: Ensure all local servers meet v.1.3.0 minimum before service registrations can be written [[GH-14924](https://github.com/hashicorp/nomad/issues/14924)]
* scheduler: Fixed a bug where version checking for disconnected clients handling was enforced across regions [[GH-14912](https://github.com/hashicorp/nomad/issues/14912)]
* servicedisco: Fixed a bug where job using checks could land on incompatible client [[GH-14868](https://github.com/hashicorp/nomad/issues/14868)]
* services: Fixed a regression where check task validation stopped allowing some configurations [[GH-14864](https://github.com/hashicorp/nomad/issues/14864)]
* ui: Fixed line charts to update x-axis (time) where relevant [[GH-14814](https://github.com/hashicorp/nomad/issues/14814)]
* ui: Fixes an issue where service tags would bleed past the edge of the screen [[GH-14832](https://github.com/hashicorp/nomad/issues/14832)]
* variables: Fixed a bug where Nomad version checking was not enforced for writing to variables [[GH-14912](https://github.com/hashicorp/nomad/issues/14912)]
* variables: Fixed a bug where getting empty results from listing variables resulted in a permission denied error. [[GH-15012](https://github.com/hashicorp/nomad/issues/15012)]

## 1.4.1 (October 06, 2022)

BUG FIXES:

* keyring: Fixed a panic that can occur during upgrades to 1.4.0 when initializing the keyring [[GH-14821](https://github.com/hashicorp/nomad/issues/14821)]

## 1.4.0 (October 04, 2022)

FEATURES:

* **ACL Roles:** Added support for ACL Roles. [[GH-14320](https://github.com/hashicorp/nomad/issues/14320)]
* **Nomad Native Service Discovery**: Add built-in support for checks on Nomad services [[GH-13715](https://github.com/hashicorp/nomad/issues/13715)]
* **Variables:** Added support for storing encrypted configuration values. [[GH-13000](https://github.com/hashicorp/nomad/issues/13000)]
* **UI Services table:** Display task-level services in addition to group-level services. [[GH-14199](https://github.com/hashicorp/nomad/issues/14199)]

BREAKING CHANGES:

* audit (Enterprise): fixed inconsistency in event filter logic [[GH-14212](https://github.com/hashicorp/nomad/issues/14212)]
* cli: `eval status -json` no longer supports listing all evals in JSON. Use `eval list -json`. [[GH-14651](https://github.com/hashicorp/nomad/issues/14651)]
* core: remove support for raft protocol version 2 [[GH-13467](https://github.com/hashicorp/nomad/issues/13467)]

SECURITY:

* client: recover from panics caused by artifact download to prevent the Nomad client from crashing [[GH-14696](https://github.com/hashicorp/nomad/issues/14696)]

IMPROVEMENTS:

* acl: ACL tokens can now be created with an expiration TTL. [[GH-14320](https://github.com/hashicorp/nomad/issues/14320)]
* api: return a more descriptive error when /v1/acl/bootstrap fails to decode request body [[GH-14629](https://github.com/hashicorp/nomad/issues/14629)]
* autopilot: upgrade to raft-autopilot library [[GH-14441](https://github.com/hashicorp/nomad/issues/14441)]
* cli: Removed deprecated network quota fields from `quota status` output [[GH-14468](https://github.com/hashicorp/nomad/issues/14468)]
* cli: `acl policy info` output format has changed to improve readability with large policy documents [[GH-14140](https://github.com/hashicorp/nomad/issues/14140)]
* cli: `operator debug` now writes newline-delimited JSON files for large collections [[GH-14610](https://github.com/hashicorp/nomad/issues/14610)]
* cli: ignore `-hcl2-strict` when -hcl1 is set. [[GH-14426](https://github.com/hashicorp/nomad/issues/14426)]
* cli: warn destructive update only when count is greater than 1 [[GH-13103](https://github.com/hashicorp/nomad/issues/13103)]
* client: Add built-in support for checks on nomad services [[GH-13715](https://github.com/hashicorp/nomad/issues/13715)]
* client: re-enable nss-based user lookups [[GH-14742](https://github.com/hashicorp/nomad/issues/14742)]
* connect: add namespace, job, and group to Envoy stats [[GH-14311](https://github.com/hashicorp/nomad/issues/14311)]
* connect: add nomad environment variables to envoy bootstrap [[GH-12959](https://github.com/hashicorp/nomad/issues/12959)]
* consul: Allow interpolation of task environment values into Consul Service Mesh configuration [[GH-14445](https://github.com/hashicorp/nomad/issues/14445)]
* consul: Enable setting custom tagged_addresses field [[GH-12951](https://github.com/hashicorp/nomad/issues/12951)]
* core: constraint operands are now compared numerically if operands are numbers [[GH-14722](https://github.com/hashicorp/nomad/issues/14722)]
* deps: Update fsouza/go-dockerclient to v1.8.2 [[GH-14112](https://github.com/hashicorp/nomad/issues/14112)]
* deps: Update go.etcd.io/bbolt to v1.3.6 [[GH-14025](https://github.com/hashicorp/nomad/issues/14025)]
* deps: Update google.golang.org/grpc to v1.48.0 [[GH-14103](https://github.com/hashicorp/nomad/issues/14103)]
* deps: Update gopsutil for improvements in fingerprinting on non-Linux platforms [[GH-14209](https://github.com/hashicorp/nomad/issues/14209)]
* deps: Updated `github.com/armon/go-metrics` to `v0.4.1` which includes a performance improvement for Prometheus sink [[GH-14493](https://github.com/hashicorp/nomad/issues/14493)]
* deps: Updated `github.com/hashicorp/go-version` to `v1.6.0` [[GH-14364](https://github.com/hashicorp/nomad/issues/14364)]
* deps: remove unused darwin C library [[GH-13894](https://github.com/hashicorp/nomad/issues/13894)]
* fingerprint: Add node attribute for number of reservable cores: `cpu.num_reservable_cores` [[GH-14694](https://github.com/hashicorp/nomad/issues/14694)]
* fingerprint: Consul and Vault attributes are no longer cleared on fingerprinting failure [[GH-14673](https://github.com/hashicorp/nomad/issues/14673)]
* jobspec: Added `strlen` HCL2 function to determine the length of a string [[GH-14463](https://github.com/hashicorp/nomad/issues/14463)]
* server: Log when a node's eligibility changes [[GH-14125](https://github.com/hashicorp/nomad/issues/14125)]
* ui: Display different message when trying to exec into a job with no task running. [[GH-14071](https://github.com/hashicorp/nomad/issues/14071)]
* ui: add service discovery, along with health checks, to job and allocation routes [[GH-14408](https://github.com/hashicorp/nomad/issues/14408)]
* ui: adds a sidebar to show in-page logs for a given task, accessible via job, client, or task group routes [[GH-14612](https://github.com/hashicorp/nomad/issues/14612)]
* ui: allow deep-dive clicks to tasks from client, job, and task group routes. [[GH-14592](https://github.com/hashicorp/nomad/issues/14592)]
* ui: attach timestamps and a visual indicator on failure to health checks in the Web UI [[GH-14677](https://github.com/hashicorp/nomad/issues/14677)]

BUG FIXES:

* api: Fixed a bug where the List Volume API did not include the `ControllerRequired` and `ResourceExhausted` fields. [[GH-14484](https://github.com/hashicorp/nomad/issues/14484)]
* cli: Ignore Vault token when generating job diff. [[GH-14424](https://github.com/hashicorp/nomad/issues/14424)]
* cli: fixed a bug in the `operator api` command where the HTTPS scheme was not always correctly calculated [[GH-14635](https://github.com/hashicorp/nomad/issues/14635)]
* cli: return exit code `255` when `nomad job plan` fails job validation. [[GH-14426](https://github.com/hashicorp/nomad/issues/14426)]
* cli: set content length on POST requests when using the `nomad operator api` command [[GH-14634](https://github.com/hashicorp/nomad/issues/14634)]
* client: Fixed bug where clients could attempt to connect to servers with invalid addresses retrieved from Consul. [[GH-14431](https://github.com/hashicorp/nomad/issues/14431)]
* core: prevent new allocations from overlapping execution with stopping allocations [[GH-10446](https://github.com/hashicorp/nomad/issues/10446)]
* csi: Fixed a bug where a volume that was successfully unmounted by the client but then failed controller unpublishing would not be marked free until garbage collection ran. [[GH-14675](https://github.com/hashicorp/nomad/issues/14675)]
* csi: Fixed a bug where the server would not send controller unpublish for a failed allocation. [[GH-14484](https://github.com/hashicorp/nomad/issues/14484)]
* csi: Fixed a data race in the volume unpublish endpoint that could result in claims being incorrectly marked as freed before being persisted to raft. [[GH-14484](https://github.com/hashicorp/nomad/issues/14484)]
* helpers: Fixed a bug where random stagger func did not protect against negative inputs [[GH-14497](https://github.com/hashicorp/nomad/issues/14497)]
* jobspec: Fixed a bug where an `artifact` with `headers` configuration would fail to parse when using HCLv1 [[GH-14637](https://github.com/hashicorp/nomad/issues/14637)]
* metrics: Update client `node_scheduling_eligibility` value with server heartbeats. [[GH-14483](https://github.com/hashicorp/nomad/issues/14483)]
* quotas (Enterprise): Fixed a server crashing panic when updating and checking a quota concurrently.
* rpc (Enterprise): check for spec changes in all regions when registering multiregion jobs [[GH-14519](https://github.com/hashicorp/nomad/issues/14519)]
* scheduler (Enterprise): Fixed bug where the scheduler would treat multiregion jobs as paused for job types that don't use deployments [[GH-14659](https://github.com/hashicorp/nomad/issues/14659)]
* template: Fixed a bug where the `splay` timeout was not being applied when `change_mode` was set to `script`. [[GH-14749](https://github.com/hashicorp/nomad/issues/14749)]
* ui: Remove extra space when displaying the version in the menu footer. [[GH-14457](https://github.com/hashicorp/nomad/issues/14457)]

## 1.3.15 (May 19, 2023)

BUG FIXES:

* bug: Corrected status description and modification time for canceled evaluations [[GH-17071](https://github.com/hashicorp/nomad/issues/17071)]
* client: Fixed a bug where restarting a terminal allocation turns it into a zombie where allocation and task hooks will run unexpectedly [[GH-17175](https://github.com/hashicorp/nomad/issues/17175)]
* client: clean up resources upon failure to restore task during client restart [[GH-17104](https://github.com/hashicorp/nomad/issues/17104)]
* scale: Fixed a bug where evals could be created with the wrong type [[GH-17092](https://github.com/hashicorp/nomad/issues/17092)]
* scheduler: Fixed a bug where implicit `spread` targets were treated as separate targets for scoring [[GH-17195](https://github.com/hashicorp/nomad/issues/17195)]
* scheduler: Fixed a bug where scores for spread scheduling could be -Inf [[GH-17198](https://github.com/hashicorp/nomad/issues/17198)]

## 1.3.14 (May 02, 2023)

IMPROVEMENTS:

* build: Update from Go 1.20.3 to Go 1.20.4 [[GH-17056](https://github.com/hashicorp/nomad/issues/17056)]
* core: Prevent `task.kill_timeout` being greater than `update.progress_deadline` [[GH-16761](https://github.com/hashicorp/nomad/issues/16761)]

BUG FIXES:

* api: Fixed filtering on maps with missing keys [[GH-16991](https://github.com/hashicorp/nomad/issues/16991)]
* build: Linux packages now have vendor label and set the default label to HashiCorp. This fix is implemented for any future releases, but will not be updated for historical releases [[GH-16071](https://github.com/hashicorp/nomad/issues/16071)]
* client: Fix CNI plugin version fingerprint when output includes protocol version [[GH-16776](https://github.com/hashicorp/nomad/issues/16776)]
* client: Fix address for ports in IPv6 networks [[GH-16723](https://github.com/hashicorp/nomad/issues/16723)]
* client: Fixed a bug where restarting proxy sidecar tasks failed [[GH-16815](https://github.com/hashicorp/nomad/issues/16815)]
* client: Prevent a panic when an allocation has a legacy task-level bridge network and uses a driver that does not create a network namespace [[GH-16921](https://github.com/hashicorp/nomad/issues/16921)]
* core: the deployment's list endpoint now supports look up by prefix using the wildcard for namespace [[GH-16792](https://github.com/hashicorp/nomad/issues/16792)]
* csi: gracefully recover tasks that use csi node plugins [[GH-16809](https://github.com/hashicorp/nomad/issues/16809)]
* docker: Fixed a bug where plugin config values were ignored [[GH-16713](https://github.com/hashicorp/nomad/issues/16713)]
* drain: Fixed a bug where drains would complete based on the server status and not the client status of an allocation [[GH-14348](https://github.com/hashicorp/nomad/issues/14348)]
* driver/exec: Fixed a bug where `cap_drop` and `cap_add` would not expand capabilities [[GH-16643](https://github.com/hashicorp/nomad/issues/16643)]
* scale: Do not allow scale requests for jobs of type system [[GH-16969](https://github.com/hashicorp/nomad/issues/16969)]
* scheduler: Fix reconciliation of reconnecting allocs when the replacement allocations are not running [[GH-16609](https://github.com/hashicorp/nomad/issues/16609)]
* scheduler: honor false value for distinct_hosts constraint [[GH-16907](https://github.com/hashicorp/nomad/issues/16907)]
* server: Added verification of cron jobs already running before forcing new evals right after leader change [[GH-16583](https://github.com/hashicorp/nomad/issues/16583)]
* services: Fixed a bug preventing group service deregistrations after alloc restarts [[GH-16905](https://github.com/hashicorp/nomad/issues/16905)]

## 1.3.13 (April 04, 2023)

SECURITY:

* build: update to Go 1.20.3 to prevent denial of service attack via malicious HTTP headers [CVE-2023-24534](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2023-24534) [[GH-16788](https://github.com/hashicorp/nomad/issues/16788)]

## 1.3.12 (March 21, 2023)

IMPROVEMENTS:

* build: Update to go1.20.2 [[GH-16427](https://github.com/hashicorp/nomad/issues/16427)]

BUG FIXES:

* client: Fixed a bug where clients using Consul discovery to join the cluster would get permission denied errors [[GH-16490](https://github.com/hashicorp/nomad/issues/16490)]
* client: Fixed a bug where cpuset initialization fails after Client restart [[GH-16467](https://github.com/hashicorp/nomad/issues/16467)]
* plugin: Add missing fields to `TaskConfig` so they can be accessed by external task drivers [[GH-16434](https://github.com/hashicorp/nomad/issues/16434)]
* services: Fixed a bug where a service would be deregistered twice [[GH-16289](https://github.com/hashicorp/nomad/issues/16289)]

## 1.3.11 (March 10, 2023)

IMPROVEMENTS:

* env/ec2: update cpu metadata [[GH-16417](https://github.com/hashicorp/nomad/issues/16417)]

BUG FIXES:

* client: Fixed a bug where clients used the serf advertise address to connect to servers when using Consul auto-discovery [[GH-16217](https://github.com/hashicorp/nomad/issues/16217)]
* docker: Fixed a bug where pause containers would be erroneously removed [[GH-16352](https://github.com/hashicorp/nomad/issues/16352)]
* scheduler: Fixed a bug where collisions in dynamic port offerings would result in spurious plan-for-node-rejected errors [[GH-16401](https://github.com/hashicorp/nomad/issues/16401)]
* server: Fixed a bug where deregistering a job that was already garbage collected would create a new evaluation [[GH-16287](https://github.com/hashicorp/nomad/issues/16287)]
* server: Fixed a bug where node updates that produced errors from service discovery or CSI plugin updates were not logged [[GH-16287](https://github.com/hashicorp/nomad/issues/16287)]
* server: Fixed a bug where the `system reconcile summaries` command and API would not return any scheduler-related errors [[GH-16287](https://github.com/hashicorp/nomad/issues/16287)]

## 1.3.10 (March 01, 2023)

BREAKING CHANGES:

* core: Ensure no leakage of evaluations for batch jobs. Prior to this change allocations and evaluations for batch jobs were never garbage collected until the batch job was explicitly stopped. The new `batch_eval_gc_threshold` server configuration controls how often they are collected. The default threshold is `24h`. [[GH-15097](https://github.com/hashicorp/nomad/issues/15097)]

IMPROVEMENTS:

* client: detect and cleanup leaked iptables rules [[GH-15407](https://github.com/hashicorp/nomad/issues/15407)]
* consul: add client configuration for grpc_ca_file [[GH-15701](https://github.com/hashicorp/nomad/issues/15701)]
* env/ec2: update cpu metadata [[GH-15770](https://github.com/hashicorp/nomad/issues/15770)]
* fingerprint: Detect CNI plugins and set versions as node attributes [[GH-15452](https://github.com/hashicorp/nomad/issues/15452)]

DEPRECATIONS:

* api: The connect `ConsulExposeConfig.Path` field is deprecated in favor of `ConsulExposeConfig.Paths` [[GH-15541](https://github.com/hashicorp/nomad/issues/15541)]
* api: The connect `ConsulProxy.ExposeConfig` field is deprecated in favor of `ConsulProxy.Expose` [[GH-15541](https://github.com/hashicorp/nomad/issues/15541)]

BUG FIXES:

* acl: Fixed a bug where creating/updating a policy which was invalid would return a 404 status code, not a 400 [[GH-16000](https://github.com/hashicorp/nomad/issues/16000)]
* agent: Make agent syslog log level follow log_level config [[GH-15625](https://github.com/hashicorp/nomad/issues/15625)]
* api: Added missing node states to NodeStatus constants [[GH-16166](https://github.com/hashicorp/nomad/issues/16166)]
* api: Fix stale querystring parameter value as boolean [[GH-15605](https://github.com/hashicorp/nomad/issues/15605)]
* api: Fixed a bug where exposeConfig field was not provided correctly when getting the jobs via the API [[GH-15541](https://github.com/hashicorp/nomad/issues/15541)]
* api: Fixed a nil pointer dereference when periodic jobs are missing their periodic spec [[GH-13845](https://github.com/hashicorp/nomad/issues/13845)]
* cgutil: handle panic coming from runc helper method [[GH-16180](https://github.com/hashicorp/nomad/issues/16180)]
* cli: Fixed a panic in `deployment status` when rollback deployments are slow to appear [[GH-16011](https://github.com/hashicorp/nomad/issues/16011)]
* connect: ingress http/2/grpc listeners may exclude hosts [[GH-15749](https://github.com/hashicorp/nomad/issues/15749)]
* consul: Fixed a bug where acceptable service identity on Consul token was not accepted [[GH-15928](https://github.com/hashicorp/nomad/issues/15928)]
* consul: Fixed a bug where consul token was not respected when reverting a job [[GH-15996](https://github.com/hashicorp/nomad/issues/15996)]
* consul: Fixed a bug where services would continuously re-register when using ipv6 [[GH-15411](https://github.com/hashicorp/nomad/issues/15411)]
* core: enforce strict ordering that node status updates are recorded after allocation updates for reconnecting clients [[GH-15808](https://github.com/hashicorp/nomad/issues/15808)]
* csi: Fixed a bug where a crashing plugin could panic the Nomad client [[GH-15518](https://github.com/hashicorp/nomad/issues/15518)]
* csi: Fixed a bug where secrets that include '=' were incorrectly rejected [[GH-15670](https://github.com/hashicorp/nomad/issues/15670)]
* csi: Fixed a bug where volumes in non-default namespaces could not be scheduled for system or sysbatch jobs [[GH-15372](https://github.com/hashicorp/nomad/issues/15372)]
* csi: Fixed potential state store corruption when garbage collecting CSI volume claims or checking whether it's safe to force-deregister a volume [[GH-16256](https://github.com/hashicorp/nomad/issues/16256)]
* docker: Fixed a bug where images referenced by multiple tags would not be GC'd [[GH-15962](https://github.com/hashicorp/nomad/issues/15962)]
* docker: Fixed a bug where infra_image did not get alloc_id label [[GH-15898](https://github.com/hashicorp/nomad/issues/15898)]
* docker: configure restart policy for bridge network pause container [[GH-15732](https://github.com/hashicorp/nomad/issues/15732)]
* event stream: Fixed a bug where undefined ACL policies on the request's ACL would result in incorrect authentication errors [[GH-15495](https://github.com/hashicorp/nomad/issues/15495)]
* fix: Add the missing option propagation_mode for volume_mount [[GH-15626](https://github.com/hashicorp/nomad/issues/15626)]
* parser: Fixed a panic in the job spec parser when a variable validation block was missing its condition [[GH-16018](https://github.com/hashicorp/nomad/issues/16018)]
* scheduler (Enterprise): Fixed a bug that prevented new allocations from multiregion jobs to be placed in situations where other regions are not involved, such as node updates. [[GH-15325](https://github.com/hashicorp/nomad/issues/15325)]
* template: Fixed a bug that caused the chage script to fail to run [[GH-15915](https://github.com/hashicorp/nomad/issues/15915)]
* ui: Fix allocation memory chart to display the same value as the CLI [[GH-15909](https://github.com/hashicorp/nomad/issues/15909)]
* ui: Fix navigation to pages for jobs that are not in the default namespace [[GH-15906](https://github.com/hashicorp/nomad/issues/15906)]
* volumes: Fixed a bug where `per_alloc` was allowed for volume blocks on system and sysbatch jobs, which do not have an allocation index [[GH-16030](https://github.com/hashicorp/nomad/issues/16030)]

## 1.3.9 (February 14, 2023)

SECURITY:

* artifact: Provide mitigations against unbounded artifact decompression [[GH-16126](https://github.com/hashicorp/nomad/issues/16126)]
* build: Update to go1.20.1 [[GH-16182](https://github.com/hashicorp/nomad/issues/16182)]

## 1.3.8 (November 21, 2022)

BUG FIXES:

* api: Ensure all request body decode errors return a 400 status code [[GH-15252](https://github.com/hashicorp/nomad/issues/15252)]
* cleanup: fixed missing timer.Reset for plan queue stat emitter [[GH-15134](https://github.com/hashicorp/nomad/issues/15134)]
* client: Fixed a bug where tasks would restart without waiting for interval [[GH-15215](https://github.com/hashicorp/nomad/issues/15215)]
* client: fixed a bug where non-`docker` tasks with network isolation would leak network namespaces and iptables rules if the client was restarted while they were running [[GH-15214](https://github.com/hashicorp/nomad/issues/15214)]
* client: prevent allocations from failing on client reconnect by retrying RPC requests when no servers are available yet [[GH-15140](https://github.com/hashicorp/nomad/issues/15140)]
* csi: Fixed race condition that can cause a panic when volume is garbage collected [[GH-15101](https://github.com/hashicorp/nomad/issues/15101)]
* device: Fixed a bug where device plugins would not fingerprint on startup [[GH-15125](https://github.com/hashicorp/nomad/issues/15125)]
* drivers: Fixed a bug where one goroutine was leaked per task [[GH-15180](https://github.com/hashicorp/nomad/issues/15180)]
* drivers: pass missing `propagation_mode` configuration for volume mounts to external plugins [[GH-15096](https://github.com/hashicorp/nomad/issues/15096)]
* event_stream: fixed a bug where dynamic port values would fail to serialize in the event stream [[GH-12916](https://github.com/hashicorp/nomad/issues/12916)]
* fingerprint: Ensure Nomad can correctly fingerprint Consul gRPC where the Consul agent is running v1.14.0 or greater [[GH-15309](https://github.com/hashicorp/nomad/issues/15309)]
* scheduler: Fixed a bug that prevented disconnected allocations to be updated after they reconnect. [[GH-15068](https://github.com/hashicorp/nomad/issues/15068)]
* scheduler: Prevent unnecessary placements when disconnected allocations reconnect. [[GH-15068](https://github.com/hashicorp/nomad/issues/15068)]
* template: Fixed a bug where template could cause agent panic on startup [[GH-15192](https://github.com/hashicorp/nomad/issues/15192)]

## 1.3.7 (October 26, 2022)

IMPROVEMENTS:

* deps: update go-memdb for goroutine leak fix [[GH-14983](https://github.com/hashicorp/nomad/issues/14983)]
* docker: improve memory usage for docker_logger [[GH-14875](https://github.com/hashicorp/nomad/issues/14875)]

BUG FIXES:

* acl: Fixed a bug where Nomad version checking for one-time tokens was enforced across regions [[GH-14911](https://github.com/hashicorp/nomad/issues/14911)]
* client: Fixed a bug where Nomad could not detect cores on recent RHEL systems [[GH-15027](https://github.com/hashicorp/nomad/issues/15027)]
* consul: Fixed a bug where services continuously re-registered [[GH-14917](https://github.com/hashicorp/nomad/issues/14917)]
* consul: atomically register checks on initial service registration [[GH-14944](https://github.com/hashicorp/nomad/issues/14944)]
* deps: Update hashicorp/raft to v1.3.11; fixes unstable leadership on server removal [[GH-15021](https://github.com/hashicorp/nomad/issues/15021)]
* nomad native service discovery: Ensure all local servers meet v.1.3.0 minimum before service registrations can be written [[GH-14924](https://github.com/hashicorp/nomad/issues/14924)]
* scheduler: Fixed a bug where version checking for disconnected clients handling was enforced across regions [[GH-14911](https://github.com/hashicorp/nomad/issues/14911)]

## 1.3.6 (October 04, 2022)

SECURITY:

* client: recover from panics caused by artifact download to prevent the Nomad client from crashing [[GH-14696](https://github.com/hashicorp/nomad/issues/14696)]

IMPROVEMENTS:

* api: return a more descriptive error when /v1/acl/bootstrap fails to decode request body [[GH-14629](https://github.com/hashicorp/nomad/issues/14629)]
* cli: ignore `-hcl2-strict` when -hcl1 is set. [[GH-14426](https://github.com/hashicorp/nomad/issues/14426)]
* cli: warn destructive update only when count is greater than 1 [[GH-13103](https://github.com/hashicorp/nomad/issues/13103)]
* consul: Allow interpolation of task environment values into Consul Service Mesh configuration [[GH-14445](https://github.com/hashicorp/nomad/issues/14445)]
* ui: Display different message when trying to exec into a job with no task running. [[GH-14071](https://github.com/hashicorp/nomad/issues/14071)]

BUG FIXES:

* api: Fixed a bug where the List Volume API did not include the `ControllerRequired` and `ResourceExhausted` fields. [[GH-14484](https://github.com/hashicorp/nomad/issues/14484)]
* cli: Ignore Vault token when generating job diff. [[GH-14424](https://github.com/hashicorp/nomad/issues/14424)]
* cli: fixed a bug in the `operator api` command where the HTTPS scheme was not always correctly calculated [[GH-14635](https://github.com/hashicorp/nomad/issues/14635)]
* cli: return exit code `255` when `nomad job plan` fails job validation. [[GH-14426](https://github.com/hashicorp/nomad/issues/14426)]
* cli: set content length on POST requests when using the `nomad operator api` command [[GH-14634](https://github.com/hashicorp/nomad/issues/14634)]
* client: Fixed bug where clients could attempt to connect to servers with invalid addresses retrieved from Consul. [[GH-14431](https://github.com/hashicorp/nomad/issues/14431)]
* csi: Fixed a bug where a volume that was successfully unmounted by the client but then failed controller unpublishing would not be marked free until garbage collection ran. [[GH-14675](https://github.com/hashicorp/nomad/issues/14675)]
* csi: Fixed a bug where the server would not send controller unpublish for a failed allocation. [[GH-14484](https://github.com/hashicorp/nomad/issues/14484)]
* csi: Fixed a data race in the volume unpublish endpoint that could result in claims being incorrectly marked as freed before being persisted to raft. [[GH-14484](https://github.com/hashicorp/nomad/issues/14484)]
* helpers: Fixed a bug where random stagger func did not protect against negative inputs [[GH-14497](https://github.com/hashicorp/nomad/issues/14497)]
* jobspec: Fixed a bug where an `artifact` with `headers` configuration would fail to parse when using HCLv1 [[GH-14637](https://github.com/hashicorp/nomad/issues/14637)]
* metrics: Update client `node_scheduling_eligibility` value with server heartbeats. [[GH-14483](https://github.com/hashicorp/nomad/issues/14483)]
* quotas (Enterprise): Fixed a server crashing panic when updating and checking a quota concurrently.
* rpc: check for spec changes in all regions when registering multiregion jobs [[GH-14519](https://github.com/hashicorp/nomad/issues/14519)]
* scheduler: Fixed bug where the scheduler would treat multiregion jobs as paused for job types that don't use deployments [[GH-14659](https://github.com/hashicorp/nomad/issues/14659)]
* template: Fixed a bug where the `splay` timeout was not being applied when `change_mode` was set to `script`. [[GH-14749](https://github.com/hashicorp/nomad/issues/14749)]
* ui: Remove extra space when displaying the version in the menu footer. [[GH-14457](https://github.com/hashicorp/nomad/issues/14457)]

## 1.3.5 (August 31, 2022)

IMPROVEMENTS:

* cgroups: use cgroup.kill interface file when using cgroups v2 [[GH-14371](https://github.com/hashicorp/nomad/issues/14371)]
* consul: Reduce load on Consul leader server by allowing stale results when listing namespaces. [[GH-12953](https://github.com/hashicorp/nomad/issues/12953)]

BUG FIXES:

* cli: Fixed a bug where forcing a periodic job would fail if the job ID prefix-matched other periodic jobs [[GH-14333](https://github.com/hashicorp/nomad/issues/14333)]
* template: Fixed a bug that could cause Nomad to panic when using `change_mode = "script"` [[GH-14374](https://github.com/hashicorp/nomad/issues/14374)]
* ui: Revert a change that resulted in UI errors when ACLs were not used. [[GH-14381](https://github.com/hashicorp/nomad/issues/14381)]

## 1.3.4 (August 25, 2022)

IMPROVEMENTS:

* api: HTTP server now returns a 429 error code when hitting the connection limit [[GH-13621](https://github.com/hashicorp/nomad/issues/13621)]
* build: update to go1.19 [[GH-14132](https://github.com/hashicorp/nomad/issues/14132)]
* cli: `operator debug` now outputs current leader to debug bundle [[GH-13472](https://github.com/hashicorp/nomad/issues/13472)]
* cli: `operator snapshot state` supports `-filter` expressions and avoids writing large temporary files [[GH-13658](https://github.com/hashicorp/nomad/issues/13658)]
* client: add option to restart all tasks of an allocation, regardless of lifecycle type or state. [[GH-14127](https://github.com/hashicorp/nomad/issues/14127)]
* client: only start poststop tasks after poststart tasks are done. [[GH-14127](https://github.com/hashicorp/nomad/issues/14127)]
* deps: Updated `github.com/hashicorp/go-discover` to latest to allow setting the AWS endpoint definition [[GH-13491](https://github.com/hashicorp/nomad/issues/13491)]
* driver/docker: Added config option to disable container healthcheck [[GH-14089](https://github.com/hashicorp/nomad/issues/14089)]
* qemu: Added option to configure `drive_interface` [[GH-11864](https://github.com/hashicorp/nomad/issues/11864)]
* sentinel: add the ability to reference the namespace and Nomad acl token in policies [[GH-14171](https://github.com/hashicorp/nomad/issues/14171)]
* template: add script change_mode that allows scripts to be executed on template change [[GH-13972](https://github.com/hashicorp/nomad/issues/13972)]
* ui: Add button to restart all tasks in an allocation. [[GH-14223](https://github.com/hashicorp/nomad/issues/14223)]
* ui: add general keyboard navigation to the Nomad UI [[GH-14138](https://github.com/hashicorp/nomad/issues/14138)]

BUG FIXES:

* api: cleanup whitespace from failed api response body [[GH-14145](https://github.com/hashicorp/nomad/issues/14145)]
* cli: Fixed a bug where job validation requeset was not sent to leader [[GH-14065](https://github.com/hashicorp/nomad/issues/14065)]
* cli: Fixed a bug where the memory usage reported by Allocation Resource Utilization is zero on systems using cgroups v2 [[GH-14069](https://github.com/hashicorp/nomad/issues/14069)]
* cli: Fixed a bug where vault token not respected in plan command [[GH-14088](https://github.com/hashicorp/nomad/issues/14088)]
* client/logmon: fixed a bug where logmon cannot find nomad executable [[GH-14297](https://github.com/hashicorp/nomad/issues/14297)]
* client: Fixed a bug where cpuset initialization would not work on first agent startup [[GH-14230](https://github.com/hashicorp/nomad/issues/14230)]
* client: Fixed a bug where user lookups would hang or panic [[GH-14248](https://github.com/hashicorp/nomad/issues/14248)]
* client: Fixed a problem calculating a services namespace [[GH-13493](https://github.com/hashicorp/nomad/issues/13493)]
* csi: Fixed a bug where volume claims on lost or garbage collected nodes could not be freed [[GH-13301](https://github.com/hashicorp/nomad/issues/13301)]
* template: Fixed a bug where job templates would use `uid` and `gid` 0 after upgrading to Nomad 1.3.3, causing tasks to fail with the error `failed looking up user: managing file ownership is not supported on Windows`. [[GH-14203](https://github.com/hashicorp/nomad/issues/14203)]
* ui: Fixed a bug that caused the allocation details page to display the stats bar chart even if the task was pending. [[GH-14224](https://github.com/hashicorp/nomad/issues/14224)]
* ui: Removes duplicate breadcrumb header when navigating from child job back to parent. [[GH-14115](https://github.com/hashicorp/nomad/issues/14115)]
* vault: Fixed a bug where Vault clients were recreated when the server configuration was reloaded, even if there were no changes to the Vault configuration. [[GH-14298](https://github.com/hashicorp/nomad/issues/14298)]
* vault: Fixed a bug where changing the Vault configuration `namespace` field was not detected as a change during server configuration reload. [[GH-14298](https://github.com/hashicorp/nomad/issues/14298)]

## 1.3.3 (August 05, 2022)

IMPROVEMENTS:

* build: Update go toolchain to 1.18.5 [[GH-13956](https://github.com/hashicorp/nomad/pull/13956)]
* csi: Add `stage_publish_base_dir` field to `csi_plugin` block to support plugins that require a specific staging/publishing directory for mounts [[GH-13919](https://github.com/hashicorp/nomad/issues/13919)]
* qemu: use shorter socket file names to reduce the chance of hitting the max path length [[GH-13971](https://github.com/hashicorp/nomad/issues/13971)]
* template: Expose consul-template configuration options at the client level for `nomad_retry`. [[GH-13907](https://github.com/hashicorp/nomad/issues/13907)]
* template: Templates support new uid/gid parameter pair [[GH-13755](https://github.com/hashicorp/nomad/issues/13755)]
* ui: Reorder and apply the same style to the Evaluations list page filters to match the Job list page. [[GH-13866](https://github.com/hashicorp/nomad/issues/13866)]

BUG FIXES:

* acl: Fixed a bug where the timestamp for expiring one-time tokens was not deterministic between servers [[GH-13737](https://github.com/hashicorp/nomad/issues/13737)]
* deployments: Fixed a bug that prevented auto-approval if canaries were marked as unhealthy during deployment [[GH-14001](https://github.com/hashicorp/nomad/issues/14001)]
* metrics: Fixed a bug where blocked evals with no class produced no dc:class scope metrics [[GH-13786](https://github.com/hashicorp/nomad/issues/13786)]
* namespaces: Fixed a bug that allowed deleting a namespace that contained a CSI volume [[GH-13880](https://github.com/hashicorp/nomad/issues/13880)]
* qemu: restore the monitor socket path when restoring a QEMU task. [[GH-14000](https://github.com/hashicorp/nomad/issues/14000)]
* servicedisco: Fixed a bug where non-unique services would escape job validation [[GH-13869](https://github.com/hashicorp/nomad/issues/13869)]
* ui: Add missing breadcrumb in the Evaluations page. [[GH-13865](https://github.com/hashicorp/nomad/issues/13865)]
* ui: Fixed a bug where task memory was reported as zero on systems using cgroups v2 [[GH-13670](https://github.com/hashicorp/nomad/issues/13670)]

## 1.3.2 (July 13, 2022)

IMPROVEMENTS:

* agent: Added delete support to the eval HTTP API [[GH-13492](https://github.com/hashicorp/nomad/issues/13492)]
* agent: emit a warning message if the agent starts with `bootstrap_expect` set to an even number. [[GH-12961](https://github.com/hashicorp/nomad/issues/12961)]
* agent: logs are no longer buffered at startup when logging in JSON format [[GH-13076](https://github.com/hashicorp/nomad/issues/13076)]
* api: enable setting `?choose` parameter when querying services [[GH-12862](https://github.com/hashicorp/nomad/issues/12862)]
* api: refactor ACL check when using the all namespaces wildcard in the job and alloc list endpoints [[GH-13608](https://github.com/hashicorp/nomad/issues/13608)]
* api: support Authorization Bearer header in lieu of X-Nomad-Token header [[GH-12534](https://github.com/hashicorp/nomad/issues/12534)]
* bootstrap: Added option to allow for an operator generated bootstrap token to be passed to the `acl bootstrap` command [[GH-12520](https://github.com/hashicorp/nomad/issues/12520)]
* cli: Added `delete` command to the eval CLI [[GH-13492](https://github.com/hashicorp/nomad/issues/13492)]
* cli: Added `scheduler get-config` and `scheduler set-config` commands to the operator CLI [[GH-13045](https://github.com/hashicorp/nomad/issues/13045)]
* cli: always display job ID and namespace in the `eval status` command [[GH-13581](https://github.com/hashicorp/nomad/issues/13581)]
* cli: display namespace and node ID in the `eval list` command and when `eval status` matches multiple evals [[GH-13581](https://github.com/hashicorp/nomad/issues/13581)]
* cli: update default redis and use nomad service discovery [[GH-13044](https://github.com/hashicorp/nomad/issues/13044)]
* client: added more fault tolerant defaults for template configuration [[GH-13041](https://github.com/hashicorp/nomad/issues/13041)]
* core: Added the ability to pause and un-pause the eval broker and blocked eval broker [[GH-13045](https://github.com/hashicorp/nomad/issues/13045)]
* core: On node updates skip creating evaluations for jobs not in the node's datacenter. [[GH-12955](https://github.com/hashicorp/nomad/issues/12955)]
* core: automatically mark clients with recurring plan rejections as ineligible [[GH-13421](https://github.com/hashicorp/nomad/issues/13421)]
* driver/docker: Eliminate excess Docker registry pulls for the `infra_image` when it already exists locally. [[GH-13265](https://github.com/hashicorp/nomad/issues/13265)]
* fingerprint: add support for detecting kernel architecture of clients. (attribute: `kernel.arch`) [[GH-13182](https://github.com/hashicorp/nomad/issues/13182)]
* hcl: added support for using the `filebase64` function in jobspecs [[GH-11791](https://github.com/hashicorp/nomad/issues/11791)]
* metrics: emit `nomad.nomad.plan.rejection_tracker.node_score` metric for the number of times a node had a plan rejection within the past time window [[GH-13421](https://github.com/hashicorp/nomad/issues/13421)]
* qemu: add support for guest agent socket [[GH-12800](https://github.com/hashicorp/nomad/issues/12800)]
* ui: Namespace filter query paramters are now isolated by route [[GH-13679](https://github.com/hashicorp/nomad/issues/13679)]

BUG FIXES:

* api: Fix listing evaluations with the wildcard namespace and an ACL token [[GH-13530](https://github.com/hashicorp/nomad/issues/13530)]
* api: Fixed a bug where Consul token was not respected for job revert API [[GH-13065](https://github.com/hashicorp/nomad/issues/13065)]
* cli: Fixed a bug in the names of the `node drain` and `node status` sub-commands [[GH-13656](https://github.com/hashicorp/nomad/issues/13656)]
* cli: Fixed a bug where job validate did not respect vault token or namespace [[GH-13070](https://github.com/hashicorp/nomad/issues/13070)]
* client: Fixed a bug where max_kill_timeout client config was ignored [[GH-13626](https://github.com/hashicorp/nomad/issues/13626)]
* client: Fixed a bug where network.dns block was not interpolated [[GH-12817](https://github.com/hashicorp/nomad/issues/12817)]
* cni: Fixed a bug where loopback address was not set for all drivers [[GH-13428](https://github.com/hashicorp/nomad/issues/13428)]
* connect: Added missing ability of setting Connect upstream destination namespace [[GH-13125](https://github.com/hashicorp/nomad/issues/13125)]
* core: Fixed a bug where an evicted batch job would not be rescheduled [[GH-13205](https://github.com/hashicorp/nomad/issues/13205)]
* core: Fixed a bug where blocked eval resources were incorrectly computed [[GH-13104](https://github.com/hashicorp/nomad/issues/13104)]
* core: Fixed a bug where reserved ports on multiple node networks would be treated as a collision. `client.reserved.reserved_ports` is now merged into each `host_network`'s reserved ports instead of being treated as a collision. [[GH-13651](https://github.com/hashicorp/nomad/issues/13651)]
* core: Fixed a bug where the plan applier could deadlock if leader's state lagged behind plan's creation index for more than 5 seconds. [[GH-13407](https://github.com/hashicorp/nomad/issues/13407)]
* csi: Fixed a regression where a timeout was introduced that prevented some plugins from running by marking them as unhealthy after 30s by introducing a configurable `health_timeout` field [[GH-13340](https://github.com/hashicorp/nomad/issues/13340)]
* csi: Fixed a scheduler bug where failed feasibility checks would return early and prevent processing additional nodes [[GH-13274](https://github.com/hashicorp/nomad/issues/13274)]
* docker: Fixed a bug where cgroups-v1 parent was being set [[GH-13058](https://github.com/hashicorp/nomad/issues/13058)]
* lifecycle: fixed a bug where sidecar tasks were not being stopped last [[GH-13055](https://github.com/hashicorp/nomad/issues/13055)]
* state: Fix listing evaluations from all namespaces [[GH-13551](https://github.com/hashicorp/nomad/issues/13551)]
* ui: Allow running jobs from a namespace-limited token [[GH-13659](https://github.com/hashicorp/nomad/issues/13659)]
* ui: Fix a bug that prevented viewing the details of an evaluation in a non-default namespace [[GH-13530](https://github.com/hashicorp/nomad/issues/13530)]
* ui: Fixed a bug that prevented the UI task exec functionality to work from behind a reverse proxy. [[GH-12925](https://github.com/hashicorp/nomad/issues/12925)]
* ui: Fixed an issue where editing or running a job with a namespace via the UI would throw a 404 on redirect. [[GH-13588](https://github.com/hashicorp/nomad/issues/13588)]
* ui: fixed a bug where links to jobs with "@" in their name would mis-identify namespace and 404 [[GH-13012](https://github.com/hashicorp/nomad/issues/13012)]
* volumes: Fixed a bug where additions, updates, or removals of host volumes or CSI volumes were not treated as destructive updates [[GH-13008](https://github.com/hashicorp/nomad/issues/13008)]

## 1.3.1 (May 19, 2022)

SECURITY:

* A vulnerability was identified in the go-getter library that Nomad uses for its artifacts such that a specially crafted Nomad jobspec can be used for privilege escalation onto client agent hosts. [CVE-2022-30324](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2022-30324) [[GH-13057](https://github.com/hashicorp/nomad/issues/13057)]

BUG FIXES:

* agent: fixed a panic on startup when the `server.protocol_version` config parameter was set [[GH-12962](https://github.com/hashicorp/nomad/issues/12962)]

## 1.3.0 (May 11, 2022)

FEATURES:

* **Edge compute improvements**: Added support for reconnecting healthy allocations when disconnected clients reconnect. [[GH-12476](https://github.com/hashicorp/nomad/issues/12476)]
* **Native service discovery**: Register and discover services using builtin simple service discovery. [[GH-12368](https://github.com/hashicorp/nomad/issues/12368)]

BREAKING CHANGES:

* agent: The state database on both clients and servers will automatically migrate its underlying database on startup. Downgrading to a previous version of an agent after upgrading it to Nomad 1.3 is not supported. [[GH-12107](https://github.com/hashicorp/nomad/issues/12107)]
* client: The client state store will be automatically migrated to a new schema version when upgrading a client. Downgrading to a previous version of the client after upgrading it to Nomad 1.3 is not supported. To downgrade safely, users should erase the Nomad client's data directory. [[GH-12078](https://github.com/hashicorp/nomad/issues/12078)]
* connect: Consul Service Identity ACL tokens automatically generated for Connect services are now
created as Local rather than Global tokens. Nomad clusters with Connect services making cross-Consul
datacenter requests will need to ensure their Consul agents are configured with anonymous ACL tokens
of sufficient node and service read permissions. [[GH-8068](https://github.com/hashicorp/nomad/issues/8068)]
* connect: The minimum Consul version supported by Nomad's Connect integration is now Consul v1.8.0. [[GH-8068](https://github.com/hashicorp/nomad/issues/8068)]
* csi: The client filesystem layout for CSI plugins has been updated to correctly handle the lifecycle of multiple allocations serving the same plugin. Running plugin tasks will not be updated after upgrading the client, but it is recommended to redeploy CSI plugin jobs after upgrading the cluster. [[GH-12078](https://github.com/hashicorp/nomad/issues/12078)]
* raft: The default raft protocol version is now 3 so you must follow the [Upgrading to Raft Protocol 3](https://www.nomadproject.io/docs/upgrade#upgrading-to-raft-protocol-3) guide when upgrading an existing cluster to Nomad 1.3.0. Downgrading the raft protocol version is not supported. [[GH-11572](https://github.com/hashicorp/nomad/issues/11572)]

SECURITY:

* server: validate mTLS certificate names on agent to agent endpoints [[GH-11956](https://github.com/hashicorp/nomad/issues/11956)]

IMPROVEMENTS:

* agent: Switch from boltdb/bolt to go.etcd.io/bbolt [[GH-12107](https://github.com/hashicorp/nomad/issues/12107)]
* api: Add `related` query parameter to the Evaluation details endpoint [[GH-12305](https://github.com/hashicorp/nomad/issues/12305)]
* api: Add support for filtering and pagination to the jobs and volumes list endpoint [[GH-12186](https://github.com/hashicorp/nomad/issues/12186)]
* api: Add support for filtering and pagination to the node list endpoint [[GH-12727](https://github.com/hashicorp/nomad/issues/12727)]
* api: Add support for filtering, sorting, and pagination to the ACL tokens and allocations list endpoint [[GH-12186](https://github.com/hashicorp/nomad/issues/12186)]
* api: Added ParseHCLOpts helper func to ease parsing HCLv1 jobspecs [[GH-12777](https://github.com/hashicorp/nomad/issues/12777)]
* api: CSI secrets for list and delete snapshots are now passed in HTTP headers [[GH-12144](https://github.com/hashicorp/nomad/issues/12144)]
* api: `AllocFS.Logs` now explicitly closes frames channel after being canceled [[GH-12248](https://github.com/hashicorp/nomad/issues/12248)]
* api: default to using `DefaultPooledTransport` client to support keep-alive by default [[GH-12492](https://github.com/hashicorp/nomad/issues/12492)]
* api: filter values of evaluation and deployment list api endpoints [[GH-12034](https://github.com/hashicorp/nomad/issues/12034)]
* api: sort return values of evaluation and deployment list api endpoints by creation index [[GH-12054](https://github.com/hashicorp/nomad/issues/12054)]
* build: make targets now respect GOBIN variable [[GH-12077](https://github.com/hashicorp/nomad/issues/12077)]
* build: upgrade and speedup circleci configuration [[GH-11889](https://github.com/hashicorp/nomad/issues/11889)]
* cli: Added -json flag to `nomad job {run,plan,validate}` to support parsing JSON formatted jobs [[GH-12591](https://github.com/hashicorp/nomad/issues/12591)]
* cli: Added -os flag to node status to display operating system name [[GH-12388](https://github.com/hashicorp/nomad/issues/12388)]
* cli: Added `nomad operator api` command to ease querying Nomad's HTTP API. [[GH-10808](https://github.com/hashicorp/nomad/issues/10808)]
* cli: CSI secrets argument for `volume snapshot list` has been made consistent with `volume snapshot delete` [[GH-12144](https://github.com/hashicorp/nomad/issues/12144)]
* cli: Return a redacted value for mount flags in the `volume status` command, instead of `<none>` [[GH-12150](https://github.com/hashicorp/nomad/issues/12150)]
* cli: `operator debug` command now skips generating pprofs to avoid a panic on Nomad 0.11.2. 0.11.1, and 0.11.0 [[GH-12807](https://github.com/hashicorp/nomad/issues/12807)]
* cli: add `nomad config validate` command to check configuration files without an agent [[GH-9198](https://github.com/hashicorp/nomad/issues/9198)]
* cli: added `-pprof-interval` to `nomad operator debug` command [[GH-11938](https://github.com/hashicorp/nomad/issues/11938)]
* cli: display the Raft version instead of the Serf protocol in the `nomad server members` command [[GH-12317](https://github.com/hashicorp/nomad/issues/12317)]
* cli: rename the `nomad server members` `-detailed` flag to `-verbose` so it matches other commands [[GH-12317](https://github.com/hashicorp/nomad/issues/12317)]
* client: Added `NOMAD_SHORT_ALLOC_ID` allocation env var [[GH-12603](https://github.com/hashicorp/nomad/issues/12603)]
* client: Allow interpolation of the network.dns block [[GH-12021](https://github.com/hashicorp/nomad/issues/12021)]
* client: Download up to 3 artifacts concurrently [[GH-11531](https://github.com/hashicorp/nomad/issues/11531)]
* client: Enable support for cgroups v2 [[GH-12274](https://github.com/hashicorp/nomad/issues/12274)]
* client: fingerprint AWS instance life cycle option [[GH-12371](https://github.com/hashicorp/nomad/issues/12371)]
* client: set NOMAD_CPU_CORES environment variable when reserving cpu cores [[GH-12496](https://github.com/hashicorp/nomad/issues/12496)]
* connect: automatically set alloc_id in envoy_stats_tags configuration [[GH-12543](https://github.com/hashicorp/nomad/issues/12543)]
* connect: bootstrap envoy sidecars using -proxy-for [[GH-12011](https://github.com/hashicorp/nomad/issues/12011)]
* consul/connect: write Envoy bootstrapping information to disk for debugging [[GH-11975](https://github.com/hashicorp/nomad/issues/11975)]
* consul: Added implicit Consul constraint for task groups utilising Consul service and check registrations [[GH-12602](https://github.com/hashicorp/nomad/issues/12602)]
* consul: add go-sockaddr templating support to nomad consul address [[GH-12084](https://github.com/hashicorp/nomad/issues/12084)]
* consul: improve service name validation message to include maximum length requirement [[GH-12012](https://github.com/hashicorp/nomad/issues/12012)]
* core: Enable configuring raft boltdb freelist sync behavior [[GH-12107](https://github.com/hashicorp/nomad/issues/12107)]
* core: The unused protocol_version agent configuration value has been removed. [[GH-11600](https://github.com/hashicorp/nomad/issues/11600)]
* csi: Add pagination parameters to `volume snapshot list` command [[GH-12193](https://github.com/hashicorp/nomad/issues/12193)]
* csi: Added `-secret` and `-parameter` flags to `volume snapshot create` command [[GH-12360](https://github.com/hashicorp/nomad/issues/12360)]
* csi: Added support for storage topology [[GH-12129](https://github.com/hashicorp/nomad/issues/12129)]
* csi: Allow for concurrent plugin allocations [[GH-12078](https://github.com/hashicorp/nomad/issues/12078)]
* csi: Allow volumes to be re-registered to be updated while not in use [[GH-12167](https://github.com/hashicorp/nomad/issues/12167)]
* csi: Display plugin capabilities in `nomad plugin status -verbose` output [[GH-12116](https://github.com/hashicorp/nomad/issues/12116)]
* csi: Respect the verbose flag in the output of `volume status` [[GH-12153](https://github.com/hashicorp/nomad/issues/12153)]
* csi: Sort allocations in `plugin status` output [[GH-12154](https://github.com/hashicorp/nomad/issues/12154)]
* csi: add flag for providing secrets as a set of key/value pairs to delete a volume [[GH-11245](https://github.com/hashicorp/nomad/issues/11245)]
* csi: allow namespace field to be passed in volume spec [[GH-12400](https://github.com/hashicorp/nomad/issues/12400)]
* deps: Update hashicorp/raft-boltdb to v2.2.0 [[GH-12107](https://github.com/hashicorp/nomad/issues/12107)]
* deps: Update serf library to v0.9.7 [[GH-12130](https://github.com/hashicorp/nomad/issues/12130)]
* deps: Updated hashicorp/consul-template to v0.29.0 [[GH-12747](https://github.com/hashicorp/nomad/issues/12747)]
* deps: Updated hashicorp/raft to v1.3.5 [[GH-12079](https://github.com/hashicorp/nomad/issues/12079)]
* deps: Upgrade kr/pty to creack/pty v1.1.5 [[GH-11855](https://github.com/hashicorp/nomad/issues/11855)]
* deps: use gorilla package for gzip http handler [[GH-11843](https://github.com/hashicorp/nomad/issues/11843)]
* drainer: defer draining CSI plugin jobs until system jobs are drained [[GH-12324](https://github.com/hashicorp/nomad/issues/12324)]
* drivers/raw_exec: Add support for cgroups v2 in raw_exec driver [[GH-12419](https://github.com/hashicorp/nomad/issues/12419)]
* drivers: removed support for restoring tasks created before Nomad 0.9 [[GH-12791](https://github.com/hashicorp/nomad/issues/12791)]
* fingerprint: add support for detecting DigitalOcean environment [[GH-12015](https://github.com/hashicorp/nomad/issues/12015)]
* metrics: Emit metrics regarding raft boltdb operations [[GH-12107](https://github.com/hashicorp/nomad/issues/12107)]
* metrics: emit `nomad.vault.token_last_renewal` and `nomad.vault.token_next_renewal` metrics for Vault token renewal information [[GH-12435](https://github.com/hashicorp/nomad/issues/12435)]
* namespaces: Allow adding custom metadata to namespaces. [[GH-12138](https://github.com/hashicorp/nomad/issues/12138)]
* namespaces: Allow enabling/disabling allowed drivers per namespace. [[GH-11807](https://github.com/hashicorp/nomad/issues/11807)]
* raft: The default raft protocol version is now 3. [[GH-11572](https://github.com/hashicorp/nomad/issues/11572)]
* scheduler: Seed node shuffling with the evaluation ID to make the order reproducible [[GH-12008](https://github.com/hashicorp/nomad/issues/12008)]
* scheduler: recover scheduler goroutines on panic [[GH-12009](https://github.com/hashicorp/nomad/issues/12009)]
* server: Transfer Raft leadership in case the Nomad server fails to establish leadership [[GH-12293](https://github.com/hashicorp/nomad/issues/12293)]
* server: store and check previous Raft protocol version to prevent downgrades [[GH-12362](https://github.com/hashicorp/nomad/issues/12362)]
* services: Enable setting arbitrary address on Nomad or Consul service registration [[GH-12720](https://github.com/hashicorp/nomad/issues/12720)]
* template: Upgraded to from consul-template v0.25.2 to v0.28.0 which includes the sprig library of functions and more. [[GH-12312](https://github.com/hashicorp/nomad/issues/12312)]
* ui: added visual indicators for disconnected allocations and client nodes [[GH-12544](https://github.com/hashicorp/nomad/issues/12544)]
* ui: break long service tags into multiple lines [[GH-11995](https://github.com/hashicorp/nomad/issues/11995)]
* ui: change sort-order of evaluations to be reverse-chronological [[GH-12847](https://github.com/hashicorp/nomad/issues/12847)]
* ui: make buttons with confirmation more descriptive of their actions [[GH-12252](https://github.com/hashicorp/nomad/issues/12252)]

DEPRECATIONS:

* Raft protocol version 2 is deprecated and will be removed in Nomad 1.4.0. [[GH-11572](https://github.com/hashicorp/nomad/issues/11572)]

BUG FIXES:

* api: Apply prefix filter when querying CSI volumes in all namespaces [[GH-12184](https://github.com/hashicorp/nomad/issues/12184)]
* cleanup: prevent leaks from time.After [[GH-11983](https://github.com/hashicorp/nomad/issues/11983)]
* client: Fixed a bug that could prevent a preempting alloc from ever starting. [[GH-12779](https://github.com/hashicorp/nomad/issues/12779)]
* client: Fixed a bug where clients that retry blocking queries would not reset the correct blocking duration [[GH-12593](https://github.com/hashicorp/nomad/issues/12593)]
* config: Fixed a bug where the `reservable_cores` setting was not respected [[GH-12044](https://github.com/hashicorp/nomad/issues/12044)]
* core: Fixed auto-promotion of canaries in jobs with at least one task group without canaries. [[GH-11878](https://github.com/hashicorp/nomad/issues/11878)]
* core: prevent malformed plans from crashing leader [[GH-11944](https://github.com/hashicorp/nomad/issues/11944)]
* csi: Fixed a bug where `plugin status` commands could choose the incorrect plugin if a plugin with a name that matched the same prefix existed. [[GH-12194](https://github.com/hashicorp/nomad/issues/12194)]
* csi: Fixed a bug where `volume snapshot list` did not correctly filter by plugin IDs. The `-plugin` parameter is required. [[GH-12197](https://github.com/hashicorp/nomad/issues/12197)]
* csi: Fixed a bug where allocations with volume claims would fail their first placement after a reschedule [[GH-12113](https://github.com/hashicorp/nomad/issues/12113)]
* csi: Fixed a bug where allocations with volume claims would fail to restore after a client restart [[GH-12113](https://github.com/hashicorp/nomad/issues/12113)]
* csi: Fixed a bug where creating snapshots required a plugin ID instead of falling back to the volume's plugin ID [[GH-12195](https://github.com/hashicorp/nomad/issues/12195)]
* csi: Fixed a bug where fields were missing from the Read Volume API response [[GH-12178](https://github.com/hashicorp/nomad/issues/12178)]
* csi: Fixed a bug where garbage collected nodes would block releasing a volume [[GH-12350](https://github.com/hashicorp/nomad/issues/12350)]
* csi: Fixed a bug where per-alloc volumes used the incorrect ID when querying for `alloc status -verbose` [[GH-12573](https://github.com/hashicorp/nomad/issues/12573)]
* csi: Fixed a bug where plugin configuration updates were not considered destructive [[GH-12774](https://github.com/hashicorp/nomad/issues/12774)]
* csi: Fixed a bug where plugins would not restart if they failed any time after a client restart [[GH-12752](https://github.com/hashicorp/nomad/issues/12752)]
* csi: Fixed a bug where plugins written in NodeJS could fail to fingerprint [[GH-12359](https://github.com/hashicorp/nomad/issues/12359)]
* csi: Fixed a bug where purging a job with a missing plugin would fail [[GH-12114](https://github.com/hashicorp/nomad/issues/12114)]
* csi: Fixed a bug where single-use access modes were not enforced during validation [[GH-12337](https://github.com/hashicorp/nomad/issues/12337)]
* csi: Fixed a bug where the maximum number of volume claims was incorrectly enforced when an allocation claims a volume [[GH-12112](https://github.com/hashicorp/nomad/issues/12112)]
* csi: Fixed a bug where the plugin instance manager would not retry the initial gRPC connection to plugins [[GH-12057](https://github.com/hashicorp/nomad/issues/12057)]
* csi: Fixed a bug where the plugin supervisor would not restart the task if it failed to connect to the plugin [[GH-12057](https://github.com/hashicorp/nomad/issues/12057)]
* csi: Fixed a bug where volume snapshot timestamps were always zero values [[GH-12352](https://github.com/hashicorp/nomad/issues/12352)]
* csi: Fixed bug where accessing plugins was subject to a data race [[GH-12553](https://github.com/hashicorp/nomad/issues/12553)]
* csi: fixed a bug where `volume detach`, `volume deregister`, and `volume status` commands did not accept an exact ID if multiple volumes matched the prefix [[GH-12051](https://github.com/hashicorp/nomad/issues/12051)]
* csi: provide `CSI_ENDPOINT` environment variable to plugin tasks [[GH-12050](https://github.com/hashicorp/nomad/issues/12050)]
* jobspec: Fixed a bug where connect sidecar resources were ignored when using HCL1 [[GH-11927](https://github.com/hashicorp/nomad/issues/11927)]
* lifecycle: Fixed a bug where successful poststart tasks were marked as unhealthy [[GH-11945](https://github.com/hashicorp/nomad/issues/11945)]
* recommendations (Enterprise): Fixed a bug where the recommendations list RPC incorrectly forwarded requests to the authoritative region [[GH-12040](https://github.com/hashicorp/nomad/issues/12040)]
* scheduler: fixed a bug where in-place updates on ineligible nodes would be ignored [[GH-12264](https://github.com/hashicorp/nomad/issues/12264)]
* server: Write peers.json file with correct permissions [[GH-12369](https://github.com/hashicorp/nomad/issues/12369)]
* template: Fixed a bug preventing allowing all consul-template functions. [[GH-12312](https://github.com/hashicorp/nomad/issues/12312)]
* template: Fixed a bug where the default `function_denylist` would be appended to a specified list [[GH-12071](https://github.com/hashicorp/nomad/issues/12071)]
* ui: Fix the link target for CSI volumes on the task detail page [[GH-11896](https://github.com/hashicorp/nomad/issues/11896)]
* ui: Fixed a bug where volumes were being incorrectly linked when per_alloc=true [[GH-12713](https://github.com/hashicorp/nomad/issues/12713)]
* ui: fix broken link to task-groups in the Recent Allocations table in the Job Detail overview page. [[GH-12765](https://github.com/hashicorp/nomad/issues/12765)]
* ui: fix the unit for the task row memory usage metric [[GH-11980](https://github.com/hashicorp/nomad/issues/11980)]

## Unsupported Versions

Versions of Nomad before 1.3.0 are no longer supported. See [CHANGELOG-unsupported.md](../CHANGELOG-unsupported.md) for their changelogs.
