# External Admission Controllers Operator Guide

This guide covers external admission controllers for jobs: how to configure
them, the order they run in, what happens when one fails, how to recover a
cluster that a controller has locked out, and what a controller is trusted
with.

An admission controller is a program the servers call before a job is written.
It can change the job, refuse it, or both. Wander ships no policy engine and
takes no opinion on what a rule should be; the rules live in the controller.
This release runs controllers as plugin binaries on each server. Remote
controllers over mutual TLS are a later release.

Nothing in this guide applies to a server with no controller configured. Such a
server calls no controller, writes no admission record, and publishes no
admission gossip tag.

The guide extends the [operator runbook](runbook.md). Controller authors want
[the protocol guide](../../admission/README.md) instead, which also ships a
one-file [example controller](../../admission/example/controller) to try the
configuration below against.

## Read this before the first controller

Four things decide whether a rollout can be undone. Read them in this order.

1. [Where the binaries live](#where-the-binaries-live): a directory anyone else
   can write to is refused, and so is every directory above it.
2. [Failure policy](#failure-policy): the default refuses every job write while
   a controller is down. That is the safe default and it is also a way to stop
   a cluster.
3. [Recovery](#recovery): read the runbook before you need it. A controller
   that refuses every job can only be disabled through the server
   configuration.
4. [Downgrade limits](#downgrade-limits): one admission record is enough to
   stop an older binary from reading a snapshot.

## Configure controllers

Controllers are configured in the server agent configuration and nowhere else.
No API call adds, changes or removes one, and no token or job field bypasses
one.

```hcl
server {
  enabled = true

  admission {
    plugin_dir    = "/opt/wander/admission"
    total_timeout = "10s"

    controller "nacp" {
      plugin          = "nacp"
      sha256          = "c47d3f0d1f6a2b8e4c9a7d5e3b1f8a6c2d4e7f9b0a3c5d8e1f2a4b6c8d0e3f5a"
      timeout         = "2s"
      failure_policy  = "fail"
      skip_namespaces = ["ops"]
      user            = "wander-admission"
      env = {
        NACP_CONFIG = "/etc/nacp/nacp.hcl"
      }
    }
  }
}
```

### Block keys

| Key | Default | Meaning |
| --- | --- | --- |
| `plugin_dir` | none | The only directory plugin binaries load from. A `plugin` that resolves outside it fails validation. |
| `total_timeout` | `10s` | Bounds one admission: every controller's mutate and validate call together. |
| `controller "<name>"` | none | One controller. The label names it in errors, logs, metrics and the admission record, and must be unique across every configuration file. |

| Controller key | Default | Meaning |
| --- | --- | --- |
| `plugin` | none | The name of a binary in `plugin_dir`. A controller names either this or `address`, never both and never neither. |
| `sha256` | none | The hex-encoded SHA-256 of that binary. Required for a plugin controller. |
| `timeout` | `2s` | Bounds one call to this controller. |
| `startup_timeout` | `10s` | How long the plugin has to complete its handshake before it is stopped and counts as down. |
| `failure_policy` | `fail` | What happens when this controller cannot answer: `fail` or `ignore`. |
| `skip_namespaces` | none | Namespaces this controller is not called for. |
| `max_message_size` | `16MB` | Bounds a request to and a response from this controller. It has to hold the job and the version it replaces, both as JSON. |
| `user` | none | Runs the plugin as another user. Never root, and never a member of group 0. |
| `env` | none | The plugin's whole environment, besides the handshake value. |
| `address` | none | A remote controller's gRPC address. Not implemented in this release; the key exists so a configuration written for one fails with an error that says so. |

### Validation

The whole admission block is validated before the agent starts and before a
reload is applied, so a mistake never half-applies. Each of the following fails
with an error naming the controller:

- an unknown key, in the `admission` block or in a `controller` block;
- a duplicate controller name, within one file or across several;
- a missing `sha256` on a plugin controller;
- a `plugin` that resolves outside `plugin_dir`;
- an unknown `failure_policy`;
- a non-positive `timeout` or `startup_timeout`;
- both `plugin` and `address`, or neither;
- `user` set to root, or `user` unset while the agent runs as root.

A controller also fails to start when its `user` is a member of group 0, as a
primary or a supplementary group. Such a user reads and writes whatever group 0
owns, which on a server includes the agent's configuration and its plugin
directory, so it is no safer than root itself. Name a user with its own group.

The agent warns, rather than failing, when the controllers' own timeouts add up
to more than `total_timeout`: the admission will be cut short by the total
before the last controller has had its full timeout.

### Several configuration files

Controllers are appended in `-config` file order rather than replaced, because
the list is a pipeline an operator may want to split across files. A name that
appears in two files fails validation after the merge.

## Where the binaries live

A plugin binary is only as safe as the least safe directory above it. Someone
who can write to `/opt` can replace `/opt/wander/admission` as a whole, whatever
the mode of the binary inside it says.

The server therefore refuses to start a controller unless `plugin_dir`, every
directory above it up to `/`, and the binary itself are:

- owned by root or by the agent's own user, and
- not writable by group or others.

A directory with the sticky bit set is accepted when the entry below it is
owned by root or the agent's user, because the sticky bit stops anyone else
renaming or replacing that entry. That ownership is read from the entry itself:
a symlink is judged by who owns the link, not by who owns the directory it
currently points at, because the owner of the link is who can retarget it. The
plugin directory itself has no entry below it on the walk, so the sticky bit
does not excuse it. Otherwise symlinks are followed: what matters is the file
that would be run, not the name used to reach it.

Prepare the directory as root:

```shell
install -d -o root -g root -m 0755 /opt/wander/admission
install -o root -g root -m 0555 ./nacp /opt/wander/admission/nacp
sha256sum /opt/wander/admission/nacp
```

Put the checksum in the controller's `sha256`.

### What the server does with the binary

Hashing a path and then running the path leaves a window in which the file can
be swapped. The server does not do that. It opens the binary once, copies the
open file into a directory under the agent's data directory that only the agent
can write, hashes the copy, and runs the copy. A swap of the configured file
between the check and the start therefore changes nothing: the bytes that were
hashed are the bytes that run.

A controller with a `user` set has to be able to reach that copy. The server
makes its own staging directories traversable, but it cannot widen the data
directory above them: a `data_dir` of mode `0700` leaves the copy unreachable
and the plugin fails to start with a permission error. Give `data_dir` itself
`0711` (or `0755`) and keep what matters under it closed instead — the server's
own `0700` subdirectory holds the keyring, the Raft data and the TLS keys, and
nothing in it becomes readable by doing this:

```shell
chmod 0711 /opt/wander
```

The same error means a filesystem mounted `noexec`, which the server's message
names as the other cause.

The checksum is verified again before every start and every restart. A mismatch
keeps the plugin stopped, logs both the configured and the observed value, and
sends calls through the controller's failure policy. The checksum of each
plugin is logged at start and on every reload.

A plugin starts with an empty environment: the go-plugin handshake variables
and the controller's `env`, and nothing else. The server's own environment,
`VAULT_TOKEN` included, never reaches a plugin.

## Pipeline order

Admission runs on `register`, `revert`, `plan`, `validate`, `scale` and
`dispatch`. The operation is decided by the server, never read from a field of
the request.

For a job write the order is:

1. The request's own checks: the coarse ACL check, the `sentinel-override`
   check, whether registrations are allowed at all, and `PreserveCounts` if the
   request asked for it.
2. Canonicalisation, which fills in the defaults of the job as submitted.
3. **External mutators**, in configured order.
4. Canonicalisation again, so a controller's addition is filled in like
   anything else.
5. The built-in mutators, in their existing order: Connect, expose checks,
   implicit identities, implied constraints, node pool.
6. The built-in validators, which decide whether the job is well formed.
7. **External validators**, in configured order, and only when the built-in
   validators found no violations.
8. The version gate, which refuses a job using a feature the region's older
   servers do not understand.

Order inside the external stages is the configured order. One mutator may read
what an earlier one set, and the last writer of a field wins; the admission
record names that last writer.

`scale` and `dispatch` run **external validators only**. No mutator and no
built-in hook runs for them, so with no controller configured both are
byte-for-byte what they were before. A controller that did not list `scale` or
`dispatch` among its operations is not called for them.

Periodic launches and the deployment watcher's automatic revert run no
controller: they replay a job version that was already admitted.

`validate` calls controllers only for a caller holding `submit-job`, and
otherwise returns a warning saying the controllers did not run.

### What a controller may not change

A controller answers a mutate call with an RFC 6902 JSON patch. A patch that
names any of the following, compared case-insensitively on the top-level
segment, is refused outright:

`ID`, `Namespace`, `Region`, `ParentID`, `Dispatched`,
`DispatchIdempotencyToken`, `NomadTokenID`, `VaultToken`, `ConsulToken`,
`Version`, `Stable`, `Status`, `StatusDescription`, `CreateIndex`,
`ModifyIndex`, `JobModifyIndex`, `SubmitTime`, `Payload`.

A dispatched job's `Payload` is guarded on every operation, not only on a
`dispatch`: it is never sent to a controller at all, and a `revert` registers a
stored child job that carries one. On a `dispatch` the child's
`ParameterizedJob` and `Meta` are guarded as well, because the server builds
them from the parent and the request.

So is a patch that replaces the whole document, a `move` or `copy` whose `from`
names a guarded field, and a patch of more than 1,000 operations. An operation
is refused if it carries anything but the RFC 6902 members `op`, `path`, `from`
and `value`, if it carries one of them twice, or if it spells one in another
case: the library that applies a patch reads the exact lower-case keys, so
anything else would let the check read one path and the application use another.

Size is bounded three times over, because checking only the result is too late:
a patch larger than the controller's `max_message_size` is refused before it is
applied, the growth a `copy` may cause is bounded while it is applied, and the
result is checked against the same limit afterwards. After the patch is applied,
every guarded field is compared against the job as it was and any difference
fails the request.

None of this is subject to `failure_policy`. A refused patch is the job's
problem, not the controller's availability, and it is reported as the violation
code `wander.patch_refused`.

## Failure policy

A failure policy covers a controller that cannot answer — it is down, it timed
out, it crashed, its binary no longer matches its checksum. It never covers a
controller that answered with a violation: a rejection is a verdict, and no
policy ignores one.

| Policy | A controller that cannot answer |
| --- | --- |
| `fail` (default) | The write is refused. |
| `ignore` | The controller is skipped. A skipped mutator's patch is dropped; a skipped validator counts as no violations. |

A skip — under `ignore`, or because of `skip_namespaces` — is logged, counted
in `wander.admission.skips`, recorded in the admission record and returned to
the submitter as a warning naming the controller. Under `fail` nothing is
skipped: the write is refused, so there is no record to write it to. A mutator
failure stops the pipeline; validator failures are collected and reported
together with any violations.

`fail` is the default because a controller that is down would otherwise
silently stop enforcing the rules it exists for. It is also the reason a
cluster can be locked out: see [recovery](#recovery).

### What the submitter sees

| Outcome | HTTP | Content |
| --- | --- | --- |
| A validator or a guard refused the job | 400 | Every violation at once, each as `<controller>: <code>: <message>`. |
| A controller could not be asked, under `fail` | 500 | The controller's name and what went wrong, with the code `wander.controller_unavailable`. |
| A controller was skipped, under `ignore` | 200 | A warning naming the controller. |

`job validate` keeps its existing shape: validation errors in
`ValidationErrors` with HTTP 200, and an RPC error for a technical failure.

Every violation is reported at once, so a submitter does not have to fix one
rule, resubmit, and find the next.

## Reload

Send `SIGHUP` to the agent process to reload its configuration. The whole
admission block is validated first, so an admission error refuses the reload
rather than applying half of it.

A reload restarts only the controllers whose `plugin`, `sha256`, `user` or `env`
changed. Changes to `skip_namespaces`, `timeout`, `failure_policy` and
`max_message_size` are applied in place, without restarting anything. A plugin
that is being replaced finishes the calls already in flight.

This is what makes [recovery](#recovery) quick: widening `skip_namespaces` or
moving a controller to `failure_policy = "ignore"` takes a reload, not a
restart.

## Consistency across servers

Every server runs its own copy of every controller. A server whose
configuration differs from its peers' admits jobs differently depending on
which server a write reaches, which is hard to see from the outside.

Each server therefore publishes the first 16 hex characters of its admission
configuration fingerprint as the serf tag `wander_admission`. A server with no
controller configured publishes no tag. The tag is updated on reload, and
`server members -verbose` shows it:

```shell
wander server members -verbose
```

A server warns, naming the peer, when a same-region peer's tag differs from its
own, or is present where its own is absent — at start, after each reload, and
when a peer's tags change. The warning is repeated once per peer and
fingerprint, not once per gossip event.

The fingerprint covers the controllers and their settings. Two servers with the
same controllers in a different order have different fingerprints, because
order changes what the pipeline does.

The published fingerprint carries the **names** of the variables in a
controller's `env` and not their values. A value can be a token or a password,
and the tag is readable by anyone who may list the region's members, who could
otherwise test guesses for it against the digest. The cost is that two servers
whose controllers differ only in the value of an `env` variable publish the same
tag, so that one case is not caught by the peer comparison. A reload still
restarts the controller and names it in the server log, so the change itself is
not invisible.

## The admission record

The server that handled an admitted write attaches a record to it, and the FSM
stores the record in its own state table in the same transaction as the job,
keyed by namespace, job ID and version. It is not a field of the job, so job
diffs and `SpecChanged` are unaffected.

A record names the controllers that ran, what each of them did, the fields each
of them changed as RFC 6901 pointers, the violation codes, what kind of caller
asked, the configuration fingerprint and the durations. **It never carries a
value**: a path can contain a group, task or service name, but not a field's
contents and never a token.

It does not say which ACL token submitted the job. A record is readable with
`read-job` on its namespace, and through the event stream, and whoever may read
a job is not necessarily allowed to know who submitted it. The accessor ID and
the token name are in the server log instead, where the request ID ties them
back to the record. For a workload the record does carry the job, allocation and
task, because a reader who may read the record may already read that job.

Read one:

```shell
wander job inspect -admission my-job
curl -s "$WANDER_ADDR/v1/job/my-job/admission?version=7" | jq .
```

`job inspect` without the flag still prints the stored job unchanged, and adds
a one-line note on stderr when the record shows changes. The note is left out
for `-json` and `-t`, and a 404, a 403 or an older server is ignored silently.
The UI's Definition tab shows the same summary and can show the stored job with
a marker on every line a controller provided.

Records follow the job version they belong to: one is deleted when that version
is evicted and when the job is purged, and they are included in snapshots and
restores. The event stream carries them on the `JobAdmission` topic, which
needs `read-job` on the namespace.

Nothing is recorded when no controller is configured, when no configured
controller takes the operation, or when a resubmission changed nothing. A
controller that `skip_namespaces` kept out of an operation it does take is
recorded as skipped.

A rejection is never written to Raft. A rejected job has no Raft entry, and
writing one per rejection would let anyone holding `submit-job` fill every
server's log and snapshots. The handling server logs a rejection at info level
with the request ID, the controller names and the violation **codes** — never
the messages, which a controller writes for the submitter and may quote a field
of the job. `plan` and `validate` are dry runs: a debug log line and nothing
else.

### Version gate

The leader writes records only once every server in the region runs 0.4.0 or
later. Until then the controllers still run and still refuse jobs; the record is
logged with a warning saying it is held back. Finish the upgrade and the records
appear on the next write.

## Metrics

| Metric | Labels | Meaning |
| --- | --- | --- |
| `wander.admission.calls` | `controller`, `operation`, `call`, `result` | One call to one controller. |
| `wander.admission.call_duration` | the same | How long that call took, in milliseconds. |
| `wander.admission.skips` | `controller`, `operation`, `reason` | A controller whose answer did not count: `reason="namespace"` for `skip_namespaces`, `reason="failure_policy"` for one excused under `ignore`. |
| `wander.admission.rejections` | `operation`, `controllers` | A job the controllers refused. |

`wander.admission.rejections` rising without a matching rise in
`wander.admission.calls` with `result="rejected"` means the server is refusing
patches, not the controllers refusing jobs.

A controller that is down shows up as `calls` with `result="failed"` and, under
`ignore`, as `skips` with `reason="failure_policy"` as well. A controller that
both mutates and validates is counted once per call, so `call="mutate"` and
`call="validate"` carry their own results.

## Recovery

A controller that refuses everything, or that is down under
`failure_policy = "fail"`, stops every job write in the namespaces it covers.
Nothing a submitter can do fixes that: there is no bypass token and no job
field that opts out. Recovery is an operator action on the server
configuration.

Work through this in order. Steps 1 and 2 need no restart.

1. **Find out which controller.** The submitter's error names it. On a server:

   ```shell
   journalctl -u wander -n 200 | grep admission
   wander server members -verbose
   ```

   Compare the `wander_admission` tag across servers: a write that succeeds
   against one server and fails against another is a configuration difference,
   not a controller fault.

2. **Take the namespace out of its way.** Add the namespace to the
   controller's `skip_namespaces`, or set `failure_policy = "ignore"` if the
   controller is down rather than refusing, then send `SIGHUP` to every
   server's agent process:

   ```shell
   systemctl reload wander
   ```

   Reload validates the whole block first, so a typo refuses the reload and
   leaves the running configuration alone. Both keys are applied in place, so
   no plugin is restarted and no call in flight is lost.

3. **Redeploy the workload.** Jobs that were refused were never written, so
   nothing needs undoing; resubmit them. Jobs that were mutated wrongly are
   stored as they were mutated — revert them to the last good version:

   ```shell
   wander job revert my-job 6
   ```

   A revert runs the controllers again, under the operation `revert`, so make
   sure step 2 is in place on every server first.

4. **Restore the controller.** Fix the binary or the policy, put the checksum
   back in `sha256`, and reload. Confirm the plugin started, with its checksum,
   in the log, then remove the `skip_namespaces` entry or restore
   `failure_policy = "fail"` and reload again.

5. **Only then, restore from a snapshot.** A snapshot restore is a
   disaster-recovery action, not a step in this runbook. Admission records are
   included in snapshots, so a restore brings back the records for the versions
   it brings back.

### Locking yourself out

The configuration below refuses every write in every namespace as soon as the
plugin stops answering, with no way back except a configuration change on every
server:

```hcl
controller "everything" {
  plugin         = "strict"
  sha256         = "..."
  failure_policy = "fail"
  # no skip_namespaces
}
```

That is the correct default for a controller enforcing a security rule. Make
sure, before it goes in, that you can reach every server's configuration and
reload it without going through the job API.

## Security model

A controller is trusted like the server.

- **It sees the job.** The whole job, including secrets in `env`, `template`
  data and `meta`. Wander strips the submitted Vault and Consul tokens and a
  dispatched job's payload from the copy it sends, and never sends a token's
  secret ID or a JWT, but it cannot strip a secret an operator put in a task's
  environment.
- **It identifies the caller.** A controller receives an ACL token's accessor
  ID, name, type, policies and roles, or a workload identity's namespace, job,
  allocation, task and resolved policy names, or that the caller was anonymous
  or that ACLs are disabled. The audit record is narrower than this: see below.
- **It runs on every server.** As the agent's user unless `user` names another,
  which is recommended: the agent's own user can read the keyring, the Raft
  data and the TLS keys. It is never root.
- **It cannot change what the job is.** The guarded field list and the
  comparison after the patch mean a controller cannot move a job to another
  namespace, make it look dispatched, or restore a token Wander stripped.
- **It cannot be bypassed.** Admission runs inside the RPC endpoints, so a
  direct RPC, a server-to-server forward, `job scale` and `job dispatch` all go
  through it. A reverse proxy in front of the HTTP API does not.
- **Its record carries no values.** A record holds paths, codes, names and
  durations. Anyone with `read-job` on the namespace can read it, which is why
  it must stay that way, and why it says that an ACL token asked without saying
  which one, and why the published configuration fingerprint covers the names of
  a controller's `env` variables and not their values.
- **The configuration is not readable with `agent:read`.** `/v1/agent/self`
  returns the `admission` block with the names of each controller's `env`
  variables and `<redacted>` in place of every value.

The threats this design answers, and how, are set out in
[the threat model](#threat-model).

### Threat model

| Threat | Answer |
| --- | --- |
| A controller binary is swapped for another | The configured `sha256` is verified before every start and restart, and the server runs its own copy of the bytes it hashed, so a swap between the check and the exec changes nothing. |
| A directory above the plugin is writable by someone else | `plugin_dir`, every directory above it and the binary are checked for ownership and group or other write permission before anything runs. |
| A controller impersonates another | Controllers are identified by their configured block label, not by anything the controller reports. `Describe` reports a name for the log only. |
| A controller escalates through its patch | The guarded field list refuses the patch, the conversion back is bounded and recovered from, and every guarded field is compared again afterwards. A refused patch is not subject to `failure_policy`. |
| A controller reads the server's secrets from its environment | A plugin starts with an empty environment plus the handshake value and its own `env`. |
| A controller runs as root | Refused at validation, both when `user` is root and when `user` is unset while the agent runs as root. |
| A secret reaches the audit record or the log | The record carries paths, codes and names only. Violation messages, which a controller writes and may quote a field of the job, are returned to the submitter and never logged. A controller's own log lines have their field names capped and cleaned as well as their values, because go-plugin passes a plugin's JSON field names on as keys. |
| A reader of a record or a member list tests guesses for a secret | Nothing stored or published is a digest over a value an operator configured: the record and the gossip tag carry a fingerprint over the names of a controller's `env` variables, not their values. |
| A reader of a record learns who submitted a job | The record says that an ACL token asked and not which one. The accessor ID is in the server log, which needs access to the server rather than `read-job`. |
| A controller reads a dispatch payload | The payload is never sent. The protocol carries its size, and the field is guarded on every operation and put back after a patch. |
| A controller exhausts the server's memory with a patch | The patch is refused above `max_message_size` before it is applied, the growth a `copy` may cause is bounded while it is applied, and the result is checked again afterwards. |
| A controller's `user` has root's privileges by another route | A user whose primary **or supplementary** groups include group 0 is refused, as is a root uid or gid. |
| Anyone with `submit-job` fills the Raft log with rejections | A rejection is never written to Raft. |
| A controller is down and stops the cluster | `failure_policy`, `skip_namespaces` and a reload that applies both in place. See [recovery](#recovery). |
| Servers enforce different rules | The `wander_admission` gossip tag, and a warning naming a same-region peer whose fingerprint differs. |
| A controller sees a job it should not | `skip_namespaces` is an operator's decision. There is no submitter-side opt-out, by design: a bypass would make every rule advisory. |

## Upgrade and downgrade

### Behaviour changes with no controller configured

Two changes to the job endpoints land with this feature and apply whether or
not a controller is configured:

- `PreserveCounts` is applied before the mutators and the validators rather
  than after them. Two things follow. A request that uses it now fails with a
  retryable conflict when the stored job's `JobModifyIndex` moved while
  admission ran, instead of writing a count from a version that no longer
  exists; submit it again. And the preserved count is now validated, where
  before it was written after validation had finished.
- `job plan` now checks the request's namespace and validates the job against
  the stored version, as `job run` does. A plan that was accepted before and
  would have failed on submission now fails at plan time.

The case to watch is a job whose `scaling` block narrows `min` or `max` in the
same submission that preserves counts. A task group count outside the scaling
bounds fails validation, so a submission that preserves a count of 10 while
lowering `max` to 5 is now refused instead of being stored with a count its own
scaling policy forbids. Scale the group first, or submit the count explicitly
instead of preserving it.

### Downgrade limits {#downgrade-limits}

Once one admission record exists, an older binary cannot read the cluster's
snapshots. Plan the rollback before the first controller is configured, not
after. A server running 0.4.0 or later with no controller configured writes no
record, so configuring a controller — not upgrading — is the point of no
return.

The [roll back](runbook.md#roll-back) section of the runbook applies until then.

## Example: running NACP as a plugin

[NACP](https://github.com/mxab/nomad-admission-control-proxy) is an existing
admission controller that runs as a proxy in front of the HTTP API. Wrapping it
as a Wander plugin puts the same rules behind the RPC endpoints, where a direct
RPC cannot get past them.

The wrapper is a controller like any other: it implements `Describe`, `Mutate`
and `Validate` from
[`wander.admission.v1`](../../admission/README.md) and translates each call into
whatever NACP's own configuration expects. `Describe` reports the roles the
configured NACP rules actually use, so a validate-only configuration is never
asked to mutate:

```go
func (c *controller) Describe(context.Context, *proto.DescribeRequest) (*proto.DescribeResponse, error) {
	return &proto.DescribeResponse{
		Name:             "nacp",
		Version:          nacpVersion,
		ProtocolVersions: []uint32{admission.ProtocolVersion1},
		Roles:            c.roles, // mutate, validate, or both
		Operations: []string{
			admission.OperationRegister,
			admission.OperationRevert,
			admission.OperationPlan,
		},
	}, nil
}
```

Build it, install it with the ownership and mode
[above](#where-the-binaries-live), and configure it:

```hcl
server {
  admission {
    plugin_dir = "/opt/wander/admission"

    controller "nacp" {
      plugin         = "nacp"
      sha256         = "c47d3f0d1f6a2b8e4c9a7d5e3b1f8a6c2d4e7f9b0a3c5d8e1f2a4b6c8d0e3f5a"
      timeout        = "2s"
      failure_policy = "fail"
      user           = "wander-admission"
      env = {
        NACP_CONFIG = "/etc/nacp/nacp.hcl"
      }
    }
  }
}
```

Two things to get right when wrapping an existing proxy:

- **Build the patch by comparison.** NACP returns a whole job document. Compare
  it against the document the controller received and emit a patch for the
  difference, rather than replacing the document: a job from a newer Wander
  carries fields the wrapper does not know, and replacing the document would
  drop them.
- **Keep no state.** A server calls a controller concurrently, and a second
  mutate over the controller's own output must return an empty patch. The
  `conformance` package in the protocol module checks both.

## Troubleshooting

**The agent will not start and says a controller is invalid.** The error names
the controller and the key. Nothing started, so the previous configuration is
still what is running on the other servers; fix the file and start again.

**A plugin does not start and the log shows two checksums.** The binary on disk
is not the one `sha256` names. Re-hash the file and compare; if it changed
without you changing it, treat it as an incident before you update the
configuration.

**A plugin does not start and the log says it could not be executed.** Either
the filesystem holding the data directory is mounted `noexec`, or the
controller has a `user` set that cannot traverse down to the staged copy. See
[where the binaries live](#where-the-binaries-live).

**A job write fails with `wander.job_too_large`.** The job does not fit in one
message to that controller. Either the job is genuinely too big, or
`max_message_size` is set lower than the jobs this cluster submits. No failure
policy excuses it: a controller that was never shown the job has not allowed
it.

**Every job write fails with `wander.controller_unavailable`.** The controller
is down under `failure_policy = "fail"`. Go to [recovery](#recovery).

**A job write fails on one server and succeeds on another.** The servers'
configurations differ. Compare the `wander_admission` tag with
`server members -verbose`.

**`job plan` is refused but `job run` was not, or the other way round.** A
controller that did not list `plan` among its operations is not called for it.
The `started admission controller plugin` line in the server log lists the
`roles` and `operations` the controller reported.

**A controller changed a field and the change did not stick.** Either the field
is guarded, in which case the request failed with `wander.patch_refused`, or a
later controller wrote the same field. The admission record names the last
writer of each field.

**The record is missing for a version the controllers clearly changed.** Either
the region has a server older than 0.4.0 — the log says so — or the submission
changed nothing, in which case no new version was written either.
