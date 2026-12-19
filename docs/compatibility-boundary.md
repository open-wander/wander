# Wander Compatibility Boundary

Wander is an independent continuation of the MPL-2.0 Nomad 1.6-era codebase.
Source code from later Nomad releases must not be copied, merged, or used as an
implementation reference. Security fixes are implemented independently from
public vulnerability information and maintained dependencies.

## Source rule

Wander does not accept code copied from the HashiCorp Nomad repository. The
inherited source is fixed at the approved 1.6.5 baseline recorded in
[`docs/licenses/README.md`](licenses/README.md). Nothing further is imported
from the Nomad repository, from any branch, tag, release, pull request or fork.
The rule covers source, tests, patches, generated assets and documentation, and
it covers text that is ported, translated or paraphrased as well as text that
is copied verbatim. [CONTRIBUTING.md](../CONTRIBUTING.md) states the rule for
contributors and [the parity method](plans/license-safe-parity-method.md) lists
the evidence that compatibility work may use.

## Wander-owned names

New product behavior, browser state, configuration, release artifacts, and
user-facing branding use the Wander name. For example, the UI stores its ACL
token in the `wander_token` cookie. A new feature must not introduce a Nomad
name merely because the inherited implementation contains similar names.

## Retained compatibility names

Some Nomad names are part of the inherited on-disk or network contract and are
retained so existing 1.6-era clients, jobs, plugins, and state continue to work:

- the `/v1/...` HTTP API and `X-Nomad-Token` request header;
- existing API fields, RPC methods, job syntax, environment variables, and
  plugin protocol identifiers;
- existing Go package paths and internal type names where renaming would break
  compatibility or create a high-risk rewrite;
- the `nomad.version` client fingerprint attribute used by the inherited
  scheduler compatibility checks;
- the workload identity names that job files, tasks, and Vault or OpenBao roles
  written for the reference binary depend on: the `NOMAD_TOKEN` and
  `NOMAD_TOKEN_<name>` environment variables, the `secrets/nomad_token` and
  `secrets/nomad_<name>.jwt` files, the `nomad_*` token claims, and
  `nomadproject.io` as the default identity's audience;
- the Vault login names that job files and Vault or OpenBao auth setups
  written for the reference binary depend on: `vault_default` as the name of
  the identity a task logs in with, the `vault_role` token claim, and
  `jwt-nomad` as the default JWT auth mount.

These identifiers are compatibility surface, not an indication that Wander
tracks later Nomad source. New Wander-specific APIs should use Wander names,
while compatibility aliases should be isolated and documented.

## Compatibility version and Wander release

Every Wander agent reports two versions.

| Value | Where it appears | Value today |
|---|---|---|
| Nomad API compatibility version | the `nomad.version` client attribute, the server serf tag `build`, the `Version` field of `/v1/nodes` and `NodeListStub`, `version.ClusterCompatibilityVersion` | `1.6.5` |
| Wander release | the `wander.version` client attribute, the server serf tag `wander_version`, the `WanderVersion` field of `/v1/nodes` and `NodeListStub` | for example `0.3.0` |

The compatibility version is frozen at 1.6.5. It stays for inherited version
gates, job constraints and API clients that read it, and Wander does not
change its value. Showing it as the agent's version is deprecated. The web UI
and the CLI (`server members`, `node status -verbose`) show the Wander
release, or `unknown` for an agent that does not report one, such as a Nomad
1.6.5 agent during a migration. Raw tag and attribute listings, `-json` and
`-t` output still show both values.

New version gates use the Wander release: `ServersMeetMinimumWanderVersion`
for servers and the `wander.version` attribute for clients.

## Review rule

When a new or changed line introduces `Nomad` or `nomad`, reviewers should
classify it as either inherited compatibility surface or a naming defect. If it
is compatibility surface, a nearby comment or this document should make the
reason clear. Otherwise, use a Wander-owned name.
