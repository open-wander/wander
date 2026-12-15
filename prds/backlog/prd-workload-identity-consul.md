# PRD: Consul login through workload identity

Source: issue #204. Owner decisions are marked **Decision** with their date.

**Decision (owner, 2026-12-08):** one pull request holds the identity
groundwork and all of the Consul work: task identities, service identities,
Connect, and the Envoy bootstrap fix. The groundwork has no use without
Consul.

## 1. Introduction

Every Consul call a Wander client makes today uses one token: the client
agent's `consul.token`, or `CONSUL_HTTP_TOKEN` from its environment. Service
registration, check updates and template reads all run with it, so every job
on a client has that client's Consul permissions. The only token scoped to one
workload is the Connect Service Identity (SI) token. The servers create it
through `Node.DeriveSIToken`, which means the servers' Consul token must be
allowed to create ACL tokens.

Consul's JWT auth method removes both. The client logs in at
`POST /v1/acl/login` with a workload identity and gets an ACL token whose
roles or service identities come from the auth method's binding rules. A task
gets a token bound to a role. A service gets a token limited to its own
catalog entry and its sidecar.

The Vault and OpenBao work (`prds/backlog/prd-workload-identity-vault.md`)
already provides named identities, signing at plan apply, renewal, the JWKS
endpoint and a client login loop. This PRD adds Consul as a second login
backend, and services as a second kind of identity owner beside tasks.

Behaviour follows Nomad 2.1.1, as documented and as observed against Consul
2.1.1, except where a criterion says **Difference from Nomad**.

## 2. Goals

- A task gets a Consul token for its role without using the client agent's
  token.
- A service registers, and its sidecar bootstraps, with a token limited to
  that service.
- The servers create no Consul tokens for jobs with service identities, so
  their Consul token needs no `acl = "write"` for those jobs.
- No Consul token appears on a command line, in a saved command or in a saved
  environment.
- Jobs and agents without Consul identities keep working through the existing
  token flows, except templates in tasks without a Consul token (US-010).

## 3. Clean-room boundary

Consul login through workload identity appeared in Nomad after 1.6.5. Wander
builds it clean-room under `docs/plans/license-safe-parity-method.md`:

- Interface evidence comes from two sources only:
  - public documentation on developer.hashicorp.com. Nomad pages:
    `docs/configuration/consul`, `docs/job-specification/consul`,
    `docs/job-specification/identity` and `docs/secure/acl/consul`. Consul
    pages: `api-docs/acl` and `docs/secure/acl/auth-method/jwt`.
  - black-box observation of the official Nomad 2.1.1 and Consul 2.1.1
    binaries, recorded 2026-12-09 and 2026-12-12.
- Nobody working on this reads, fetches or uses source, tests, patches,
  changelogs or advisories from Nomad releases after 1.6.5, or from Nomad
  Enterprise. That includes the later `api` package and the Terraform
  provider source.
- Consul is used as a black box through its public API and documentation.
- The compatibility matrix (`docs/compatibility/workload-identity.json`) gains
  a row for every behaviour here, starting at `WI-B-038` and `WI-T-135`.
- Tests use synthetic data only.

## 4. User stories

### US-001: Server Consul identity configuration
**Description:** As an operator, I want the servers to add Consul identities to
jobs so that job authors do not have to declare them.

**Acceptance Criteria:**
- [ ] `consul { task_identity { aud ttl env file } service_identity { aud ttl }
  }` parses on servers. Validation and error texts are the same as for
  `vault.default_identity`, and `extra_claims` is refused.
- [ ] `env` and `file` in `service_identity` are ignored, as in Nomad, because
  a service has no task directory.
- [ ] A reload applies the blocks to jobs submitted after it. Running
  allocations keep the identities they were signed with.
- [ ] With neither block set, no Consul identity is added to any job.

### US-002: Task identity
**Description:** As a job author, I want a task that uses Consul to get a
Consul identity so that it can log in.

**Acceptance Criteria:**
- [ ] A task accepts a `consul` block with the same fields as the group block,
  in HCL1, HCL2 and the JSON API.
  - A task-level block covers that task only.
  - A group-level block covers every task in the group, including Connect
    sidecar and gateway tasks, and prestart, poststart and sidecar lifecycle
    tasks.
- [ ] At job submission, every task covered by a `consul` block that has no
  identity named `consul_default` gets one built from `task_identity`. The
  added identity shows in `job inspect`.
- [ ] A task with its own `identity { name = "consul_default" }` logs in
  whether or not a `consul` block covers it. Its identity takes precedence
  over `task_identity`.
- [ ] A task whose only use of Consul is a `template` gets no identity, as in
  Nomad.

### US-003: Task login and token delivery
**Description:** As a job author, I want my task and its templates to use a
Consul token for the task's role.

**Acceptance Criteria:**
- [ ] The client logs in at `POST /v1/acl/login`. The request body holds:
  - `AuthMethod`: `consul.task_auth_method`, which defaults to
    `nomad-workloads`;
  - `BearerToken`: the `consul_default` token;
  - `Meta`: `node_id`, and `requested_by` set to `nomad_task_<task>`.
- [ ] **Difference from Nomad:** the login request carries no
  `X-Consul-Token`. Nomad sends the client agent's token, which Consul
  ignores for login.
- [ ] The token is delivered before the template hook runs and before the
  task starts:
  - written to `secrets/consul_token` with mode 0640;
  - set in `CONSUL_TOKEN` and `CONSUL_HTTP_TOKEN`.
- [ ] Templates in the task read Consul with that token, never with the client
  agent's token.
- [ ] Login waits until the `consul_default` token is usable, as the Vault
  login does.

### US-004: Login failures
**Description:** As an operator, I want a Consul outage to delay tasks rather
than fail them, and a misconfigured auth method to be reported clearly.

**Acceptance Criteria:**
- [ ] **Decision (owner, 2026-12-09), difference from Nomad:** a failed login
  that is not a refusal is retried with the Vault login's backoff, and the
  task stays pending meanwhile. Nomad fails the allocation after one attempt
  and leaves any retry to the reschedule policy.
- [ ] A 4xx reply other than 429 is a refusal.
  - The task fails, with an event that names the auth method and gives
    Consul's error text.
  - Consul 2.1.1 answers a login that matches no binding rule with 403
    `Permission denied`.
- [ ] A transport error, a 429 or a 5xx reply is retried. Each failure is
  logged with its backoff.
- [ ] **Decision (owner, 2026-12-10):** Consul's 500 replies to a bad
  signature, an unknown key, a wrong audience or an expired JWT are retried
  like an outage. Consul's error text is not matched.
  - Retries, backoff and the choice between refusal and retry come from the
    login loop the Vault login uses. The Consul backend only sorts its replies
    into refusals and retryable errors.
- [ ] **Decision (owner, 2026-12-13):** the first failure in a run of retried
  failures emits a task event with the error, once per run, so a task left
  pending by a broken auth method shows in `alloc status`. The event comes
  from the shared login loop, so Vault and OpenBao logins emit it too.
- [ ] Errors, events and logs never contain the JWT or the Consul token.

### US-005: Token lifetime and logout
**Description:** As a Consul operator, I want every token Wander creates to be
removed when its allocation stops.

**Acceptance Criteria:**
- [ ] A task logs in once per allocation. None of these causes a new login:
  - a task restart;
  - an identity renewal, where `change_mode` is not applied to the Consul
    token;
  - a client restart.
- [ ] Every covered task logs in when the allocation starts, including a
  poststart task that has not run yet. A lifecycle task that has finished
  keeps its token until the allocation stops. Both are as observed in Nomad
  2.1.1.
- [ ] After a client restart, the token is recovered from client state and
  checked with `GET /v1/acl/token/self`.
  - A token Consul no longer holds leads to a new login.
  - If Consul cannot be reached, the recovered token is kept.
- [ ] When the allocation stops, its services are deregistered first. Once its
  tasks are killed, every task and service token of the allocation is logged
  out with `POST /v1/acl/logout`. A test finds no token of the allocation left
  in Consul.
- [ ] A failed logout is logged with the token's accessor ID, never its
  secret, so an operator can delete the token.
- [ ] **Decision (owner, 2026-12-13):** the tokens of a client that is lost
  for good are not cleaned up automatically.
  - Nomad 2.1.1 leaves them in Consul after the node is collected.
  - Deleting them from the servers would need `acl = "write"` on the servers'
    Consul token.
  - The operations guide gives the procedure: list the auth method's tokens
    with `GET /v1/acl/tokens?authmethod=<auth method>`, because
    `consul acl token list` has no auth method filter. Select those whose
    description holds the lost node's `node_id`, and delete them with the
    operator's own token.
- [ ] Tokens are not renewed. The operations guide states that the auth method
  must not set `MaxTokenTTL`, because a client never replaces an expired
  token.

### US-006: Service identities
**Description:** As a Consul operator, I want each service to have an identity
of its own so that a binding rule can limit its token to that service.

**Acceptance Criteria:**
- [ ] A `service` block accepts `identity`, at group and at task level, in
  HCL1, HCL2 and the JSON API. On a service whose provider is not `consul`,
  an identity with a `name` is accepted and one without is refused, as in
  Nomad 2.1.1. Such an identity stays in the job, but Wander neither signs it
  nor logs in with it.
- [ ] At job submission, every Consul service without an identity gets one
  built from `service_identity`. The added identity shows in `job inspect`.
  Its name, as in Nomad 2.1.1, is:
  - `consul-service_<service>-<port label>` for a group service;
  - `consul-service_<task>-<service>-<port label>` for a task service.

  A service without a port label keeps the trailing `-`, for example
  `consul-service_web-`. An `identity` on a Consul service without a `name`
  gets the same name.
- [ ] Claims:
  - A service token carries `nomad_service` and no `nomad_task`.
  - A task token carries `nomad_task` and no `nomad_service`. Consul's
    selector `"nomad_service" in value` also matches an empty claim, so an
    empty claim is not enough.
  - A service token's `sub` is
    `<region>:<namespace>:<job>:<group>:<service>:<identity name>`.
  - A test pins both claim sets.
- [ ] Service identities are signed when the plan is applied and renewed by
  the client, in the same way as task identities.

### US-007: Registration with service tokens
**Description:** As a Consul operator, I want each service registered with its
own token so that one job cannot register as another.

**Acceptance Criteria:**
- [ ] A service with an identity logs in with `consul.service_auth_method`,
  with `requested_by` set to `nomad_service_<service>`.
  - It registers itself, its checks and its sidecar with that token.
  - TTL and script check updates use the same token.
- [ ] Deregistration uses the client agent's token, as in Nomad, so it still
  works after logout.
- [ ] A service without an identity registers with the client agent's token,
  as it does today.
- [ ] A failed service login is handled as in US-004. A refused service login
  fails the allocation with the service name and Consul's error.
- [ ] **Decision (owner, 2026-12-09), difference from Nomad:** when Consul
  refuses a registration, a task event names the service and gives Consul's
  error.
  - The event is emitted once per run of failures, and retries continue as
    they do today.
  - **Decision (owner, 2026-12-10):** for a group-level service, the event
    goes to every task in the group.
  - Nomad keeps retrying with only an ERROR log, and the task keeps reporting
    healthy.

### US-008: Connect with service tokens
**Description:** As an operator, I want Connect to work without the servers
creating Consul tokens.

**Acceptance Criteria:**
- [ ] For a Connect service with an identity, the sidecar uses the service's
  login token:
  - it is written to the sidecar's `secrets/si_token` with mode 0440;
  - the Envoy bootstrap and Connect Native tasks use it;
  - no SI token is derived.
- [ ] A job whose Connect services all have identities is placed and runs
  while the servers' Consul token has no `acl = "write"`.
- [ ] Ingress, terminating and mesh gateways follow the sidecar rule, as in
  Nomad 2.1.1. The gateway service gets
  `consul-service_<service>-<port label>` and logs in with
  `service_auth_method`, and the gateway task bootstraps with that token.
- [ ] The servers write ingress and terminating gateway configuration entries
  with their own Consul token, as today.
- [ ] A terminating gateway's token needs `service:write` on every service
  linked to it, which a service-identity binding does not give, so Consul
  refuses the gateway's certificates for those services. The operations guide
  shows how to grant it, such as a role bound to that gateway's service.
- [ ] Connect services without an identity derive SI tokens as they do today.
- [ ] Connect Native tasks get the service token in `CONSUL_HTTP_TOKEN`, as
  documented.

### US-009: Envoy bootstrap without exposed secrets
**Description:** As a security reviewer, I want the Envoy bootstrap to keep
tokens and the agent's environment out of its command line and saved files.

**Acceptance Criteria:**
- [ ] **Decision (owner, 2026-12-09), difference from Nomad:**
  `consul connect envoy -bootstrap` reads its token from `secrets/si_token`
  through `-token-file`. Neither its argv nor `secrets/.envoy_bootstrap.cmd`
  contains a token. Nomad 2.1.1 passes the token with `-token`, and saves that
  command line in a 0644 file.
- [ ] The bootstrap runs with an allowlisted environment: the group's
  `NOMAD_*` variables plus the Consul TLS and namespace settings.
  - Today it inherits the client agent's whole environment and writes it to
    `secrets/.envoy_bootstrap.env`. This bug is inherited from 1.6.5.
  - After the change, an agent started with `CONSUL_HTTP_TOKEN`, `VAULT_TOKEN`
    or `NOMAD_TOKEN` passes none of them to the bootstrap or to that file.
- [ ] `CONSUL_HTTP_AUTH`, when configured, still reaches the bootstrap but is
  left out of `.envoy_bootstrap.env`.
- [ ] Both changes apply to SI tokens as well as to service tokens.
- [ ] A test runs the hook with secret-looking agent environment variables. It
  checks the argv, the environment passed and both saved files.

### US-010: Templates without a task token
**Description:** As an operator, I want to choose whether templates in tasks
without a Consul token may use the client agent's token.

**Acceptance Criteria:**
- [ ] `client { template { use_client_consul_token } }` parses. It defaults to
  false.
- [ ] **Decision (owner, 2026-12-13):** a task without a Consul token, such as
  one with only a template, has its Consul reads refused, as in Nomad. They
  fall back neither to the client agent's token nor to the Consul agent's
  default token.
  - This holds whether or not the servers set `task_identity`. Nomad 2.1.1
    refuses them in both cases, and the task stays pending on its template.
  - Existing jobs that read Consul in templates need
    `use_client_consul_token` or a Consul identity before they run on this
    version (US-011).
  - The pull request adds a `release-note:breaking-change` entry that says so.
- [ ] With `use_client_consul_token = true`, templates in such a task use the
  client agent's token. A task with a Consul token of its own always uses it.

### US-011: Documentation and integration
**Description:** As an operator, I want a documented setup, and tests against
a real Consul.

**Acceptance Criteria:**
- [ ] The operations guide gains a Consul section covering:
  - the JWT auth method against `/.well-known/jwks.json`, with
    `BoundAudiences ["consul.io"]` and claim mappings;
  - the two binding rules;
  - a task role and its policy;
  - the narrowest client token policy that still allows deregistration, and
    that this policy also lets the client token register any service;
  - no `MaxTokenTTL`, and local tokens;
  - `JWTSupportedAlgs` left unset (see section 7);
  - the extra grant a terminating gateway needs (US-008);
  - deleting the tokens of a client that is lost for good (US-005);
  - if any job reads Consul in a template, setting
    `use_client_consul_token = true` on the clients before upgrading them
    (US-010). Without it, a running task that reads Consul in a template
    keeps its last render, but the client neither watches the task nor
    re-registers its services, and with a `consul_retry` attempts limit the
    task is killed once the retries run out;
  - recovering a client upgraded without that setting: set
    `use_client_consul_token = true` and restart the client agent, so the
    restored templates render with the client's token.
- [ ] The guide shows how to move a job to identities, with
  `use_client_consul_token` set while the move is in progress.
- [ ] The integration suite runs Consul with ACLs on and deny by default.
  - New tests:
    - a template renders KV with the task's token;
    - a service registers with its own token;
    - the Connect job passes its intention with service tokens;
    - a refused login fails the task with the event.
  - The existing `TestConsul_*` tests pass unchanged.
- [ ] Every row added to the compatibility matrix cites a test.

## 5. Functional requirements

- FR-1: The servers add identities from `task_identity` and
  `service_identity`:
  - `consul_default` to tasks covered by a `consul` block;
  - `consul-service_<service>-<port label>` to every Consul service.
- FR-2: A task accepts a `consul` block, and a service accepts an `identity`
  block.
- FR-3: The client logs tasks in with `task_auth_method` and services with
  `service_auth_method`. It never sends the client agent's token with a
  login.
- FR-4: A task's token reaches `secrets/consul_token`, `CONSUL_TOKEN`,
  `CONSUL_HTTP_TOKEN` and the task's templates.
- FR-5: Failed logins are retried with backoff. A refusal fails the task, or
  the allocation when the login was for a service.
- FR-6: A task or service logs in once per allocation, with no renewal. All of
  an allocation's tokens are logged out when it stops.
- FR-7: Services register with their own token and deregister with the client
  agent's token. A refused registration emits a task event.
- FR-8: Connect sidecars and Connect Native tasks use the service token. No SI
  token is derived for a service with an identity.
- FR-9: The Envoy bootstrap reads its token from a file and runs with an
  allowlisted environment. No file it saves holds a token.
- FR-10: Templates in a task without a Consul token fall back to the client
  agent's token only when `use_client_consul_token` is set.
- FR-11: The existing token flows stay for jobs and agents without Consul
  identities, except templates in tasks without a Consul token (FR-10).
- FR-12: Errors, events and logs never contain a JWT or a Consul token.

## 6. Non-goals

- Consul namespaces, admin partitions and more than one Consul cluster, which
  are Enterprise features. `CONSUL_NAMESPACE` handling does not change.
- Renewing Consul tokens, or logging in again when an identity renews.
- Removing the existing token flows: the client agent's token for workloads
  without identities, SI token derivation, and Consul tokens submitted with a
  job.
- A `setup consul` command.
- RSA or ECDSA signing keys (see the EdDSA decision in section 7).
- Allocations that are already running when their client is upgraded. A
  restored task without a Consul token that reads Consul in a template keeps
  running on its last render while the template waits for a token. Until the
  template renders, the client neither watches the task nor re-registers its
  services. With a `consul_retry` attempts limit, the task is killed once the
  retries run out. The upgrade step in US-011 avoids this.

## 7. Technical considerations

- **Owners:** an identity belongs to a task or to a service. Signing, storage
  on the allocation, renewal and claims all go through the owner, so services
  reuse the task identity path. The Vault and Consul logins share one client
  loop: wait for a usable identity, log in, retry with backoff.
- **Admission order:** Consul identities are added after the Connect and
  expose-check admission hooks, because sidecar and gateway tasks, and their
  services, do not exist before those hooks run.
- **Login client:** a dedicated Consul API client with the agent's token and
  token file cleared, so no login, read-self or logout request carries the
  agent's token by accident.
- **Status codes:** Consul 2.1.1 answers a login that matches no binding rule
  with 403. A bad signature, an unknown key, a wrong audience or an expired
  JWT get 500 with an error text instead, so the status code cannot separate
  those refusals from an outage. They are retried (US-004).
- **EdDSA:** Wander signs identities with EdDSA, and logging in to Consul
  2.1.1 with them relies on undocumented behaviour.
  - Consul refuses `EdDSA` in `JWTSupportedAlgs`, but does not enforce the
    list at login. Wander's EdDSA tokens therefore log in with the list unset
    or set to `["RS256"]`, the `nomad setup consul` default.
  - If Consul starts enforcing the list, Wander's tokens are refused, and no
    configuration can allow them.
  - The integration suite pins a Consul version, so it catches such a change.
  - **Decision (owner, 2026-12-10):** Wander keeps signing with Ed25519 only.
    RS256 signing for the Consul audience is reconsidered only if Consul
    starts enforcing the list.
- **Registration events:** today a sync failure is counted for the whole
  client. Emitting the event needs each failure attributed to the workload
  whose registration failed.
- **Version gate:** service identities are named identities, so the existing
  named-identity version gate covers them.
- **Determinism:** service identities are signed in the plan applier before
  the Raft write, as task identities are.
- **Security review:** before merge, this needs `norman secure` and a threat
  model covering:
  - token replay across tasks and services;
  - audience confusion between Vault and Consul tokens;
  - the agent's token on the login path;
  - tokens in Envoy files and argv;
  - the agent's environment reaching tasks;
  - tokens left behind after an allocation stops;
  - the client agent's token. It still deregisters services, so it needs
    `service:write` on every service it may deregister, which also lets it
    register any of them. Service tokens stop one job registering as another,
    but not someone who holds a client's token.

## 8. Success metrics

- The integration suite runs Consul deny by default, with a client agent token
  that cannot read KV and a server Consul token without `acl = "write"`. In
  that setup:
  - a job with `consul {}` renders KV through a template;
  - a Connect job registers and passes its intention.
- After the job stops, no token it created is left in Consul.
- No file in the allocation directory holds a Consul token, apart from
  `secrets/consul_token` and `secrets/si_token`.
- The existing Consul integration tests pass unchanged.
- Every row this work adds to the compatibility matrix is resolved with a
  cited test.

## 9. Open questions

None. The questions of the first draft are answered in US-002, US-004,
US-005, US-006, US-007, US-008 and section 7.
