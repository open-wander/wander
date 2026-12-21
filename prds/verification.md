# Security review: secret block part 2 (PR #315)

PRD: [prd-secret-block.md](backlog/prd-secret-block.md), section 7 "Security review".
Date: 2026-12-21. PR head 5503cd5c8d, merge base efd738ed0a.
Scope: the PR only (Nomad and Vault providers, fetch hook, interpolation, redaction, and the getter, host volume and migrate changes it carries). Custom provider plugins are part 3 and were not reviewed.
Method: scoped `norman secure`. One threat-model agent; Track A verified 8 requirements through three lenses each (no requirement passed, so the mutation pass had nothing to run); Track B ran 6 area auditors, each finding checked by 3 skeptics (reproduce, reachable, mitigated), confirmed at 2 of 3; one completeness critic. 31 agents, read-only, tests run with `go test -overlay`. The orchestrator re-ran the redaction proof of concept by hand.

The previous report in this file (dynamic host volumes, 2026-12-03) is in git history.

## Confirmed findings

| # | Area | Severity | Finding | File | Scenario |
|---|---|---|---|---|---|
| F1 | Redaction | MEDIUM | Artifact errors leak secrets in percent-encoded form | `helper/redact/redact.go:58`, `client/allocrunner/taskrunner/getter/util.go:53,150` | A secret with any of `+ / = space @ %` used in an artifact query, option or path is re-encoded by `getURL`; the download error and `Error.URL` carry the encoded value, which `redact.String` does not match. Reaches task events (`alloc status`, UI) and the client log. Re-run by hand: secret `ab+cd/ef=gh jk` appears as `ab%2Bcd%2Fef%3Dgh+jk` (option), `ab+cd%2Fef%3Dgh+jk` (query), `ab+cd/ef=gh%20jk` (path). |
| F2 | Redaction | LOW | URL parse errors quote a fragment of a secret | `client/allocrunner/taskrunner/getter/util.go:45` | Secret in userinfo: `invalid port ":ab+cd" after host`. Exact-match redaction misses the fragment. Replace the whole interpolated source in parse errors. |
| F3 | Leakage | MEDIUM | raw_exec, exec and java log the interpolated driver config at INFO | `drivers/rawexec/driver.go:314`, `drivers/exec/driver.go:441`, `drivers/java/driver.go:454` | `${secret...}` in `config.args` lands in the client log and `/v1/agent/monitor` (agent:read). Driver code predates the PR; the PR is what routes secrets into it. |
| F4 | Leakage | LOW | Interpolated values are persisted in client `state.db` | `client/allocrunner/taskrunner/task_runner.go:962`, `client/taskenv/env.go:620`, `volume_hook.go:329` | Env and driver config containing secrets are stored in the task handle (and exec driver state). The PR body, `secrets.go:12` and `docs/operations/secrets.md:138` say values never reach disk. Same as any env value today; fix the claim or keep secrets out of the handle. |
| F5 | Leakage | LOW | Consul sync logs full tag slices at TRACE | `command/agent/consul/service_client.go:246-248,276-277` | Secrets in `tags`/`canary_tags` leave the catalogue into the client log on tag diffs (canary promotion, in-place update). |
| F6 | Lifecycle | LOW | A failed refetch on client restart kills the running task | `client/allocrunner/taskrunner/secrets_hook.go:70`, `task_runner.go:709` | The PRD says the task keeps running and the client retries before the next restart. |
| F7 | Lifecycle | LOW | A long wait keeps the starting tokens | `client/allocrunner/taskrunner/secrets_hook.go:59` | Waiting on a missing secret never picks up a rotated Vault token or identity, so it can never succeed after they expire. |
| F8 | Redaction | LOW | Short or low-entropy secret keys garble output | `client/taskenv/env.go:345` | Every key of every secret is a redaction target, including KV v2 metadata (`version` "1", `destroyed` "false"); `[redacted]` lands inside unrelated text and lets a reader infer values from where it lands. |

## Unconfirmed, raised by the critic (need a live check)

- **Vault leases.** `Fetch` reads once and stops the watcher (`secrets.go:83,91`), with `RenewToken=false`. For a dynamic engine (database, AWS) the lease is never renewed, so the credentials expire under a running task, and never revoked, so each fetch (task start, client restart) leaves live credentials until max TTL. The docs do not mention leases or dynamic engines.
- **`kv` engine on a KV v2 mount.** `${secret.x.data}` resolves to the whole map printed with `fmt.Sprint`, where the docs say a wrong engine leaves references literal (`secrets.go:157-184`, `docs/operations/secrets.md:95`).
- **`CONSUL_HTTP_TOKEN`.** `conf.Consul` is left unset, so `Finalize` loads the agent's Consul token into an unused client (`secrets.go:83`). Not traced further.

## Rejected

None of the 11 Track B findings were rejected; the authorisation auditor reported none. Note for later reviews: the duplicate reports of F1 (four auditors) and F4 (three) are merged above.

## Track A

| Req | Requirement | Verdict | Notes |
|---|---|---|---|
| R1 | No secret in logs, events, API, state or alloc files | FAIL | F1, F3, F4, F5 |
| R2 | Artifact errors redacted, incl. escaped forms | FAIL | F1, F2 |
| R3 | Host volume and migrate redaction correct | PARTIAL | Moved to `helper/redact` with no behaviour change. Overlapping values leak a suffix (`[redacted]ef`); uppercase `\u`, `\/` and double-escaped JSON not matched. Plugin half deferred to part 3. |
| R4 | No cross-job or cross-namespace reads | PARTIAL | Holds by reading: task tokens only, server claim-namespace check stops `config.namespace` widening, dedup is per task. Not tested at hook level (an empty `NomadToken` mutation stayed green); Vault tests use the root token. |
| R5 | Secrets interpolated only in allowed fields | PARTIAL | Direct references are confined. An env var that interpolates a secret puts the value into `EnvMap`, so `${env.X}` in service meta, checks and template destination reads it. In-place update path (`Builder.UpdateTask`) not checked. |
| R6 | Memory only, refetched on client restart | FAIL | F4, F6; task restart reuses values, which breaks dynamic leases (see above). |
| R7 | Fingerprinting executes nothing | PARTIAL | Built-ins report 1.0.0 as documented, guarded by a test that a mutation turned red. No plugin machinery yet: re-check in part 3. |
| R8 | Tags reach the catalogue only, documented | FAIL | Warning present (`docs/operations/secrets.md:120`); F5 leaks further. |

## Threat model (summary)

- Assets: secret values (in `Builder.secretVars`), the task's Vault token and workload identity, namespace and job isolation.
- Boundaries: client to Nomad server (in-memory dialer), client to Vault, client to getter subprocess, client to artifact server, task to host.
- PRD points 1, 2, 6 and 7 are in scope and covered by the findings above. Point 6 holds through server ACLs; with ACLs disabled any job reads any namespace's variables, as templates already can.
- Points 3, 4 and 5 are part 3. Part 3 must: redact every plugin `env` value and fetched value from plugin errors and bound their length; run plugins with a minimal environment, document the user they run as, and check the plugin directory's ownership and mode; refuse a configuration where `host_volume_plugin_dir` and the secrets plugin directory overlap.

## Not covered

The UI and `api` package; s3, gcs and hg getter error formats; the git getter keeping URL credentials in `.git/config` (served by `/v1/client/fs`); consul-template's own TRACE logging of read responses; a malicious artifact server echoing values in its response body; secrets in driver args visible in the host process list; live Vault dynamic-secret behaviour.
