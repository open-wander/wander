# Dynamic Host Volumes Operator Guide

This guide covers dynamic host volumes, which are new in Wander 0.1.2: the
client configuration, the upgrade from 0.1.1, the limits on downgrading, the
operations on volumes, plugins, ACLs, metrics, troubleshooting, and the
differences from Nomad. It also holds a migration runbook with a rehearsal that
is run by the integration suite.

A dynamic host volume is a directory on one client that the servers know about.
The servers keep a record of each volume, place new volumes on a node, and
refuse to remove a volume that an allocation or a task group claim still uses.
Static `host_volume` blocks in the client configuration are unchanged and keep
working next to them.

The guide extends the [operator runbook](runbook.md). The evidence
for each rule below is in the
[provenance record](../compatibility/dynamic-host-volumes-provenance.md).

## Read this before the first volume

Three things decide whether a rollout can be undone. Read them in this order
before any volume is created or registered.

1. [Configure clients](#configure-clients) and
   [upgrade from 0.1.1](#upgrade-from-011): upgrade the binary first, then add
   the configuration keys.
2. [Downgrade limits](#downgrade-limits): one volume is enough to stop an older
   binary from reading a snapshot.
3. [Raft state warning](#raft-state-warning): Wander writes new records and
   converts nothing.

## Configure clients

Two client settings control where dynamic host volumes live:

```hcl
client {
  enabled = true

  host_volumes_dir       = "/var/lib/wander/host_volumes"
  host_volume_plugin_dir = "/var/lib/wander/host_volume_plugins"
}
```

| Key | Default | Meaning |
| --- | --- | --- |
| `host_volumes_dir` | `<data_dir>/host_volumes` | The directory under which volumes created by a plugin are stored, one directory per volume, named by the volume ID. |
| `host_volume_plugin_dir` | `<data_dir>/host_volume_plugins` | The directory searched for external plugin executables. |

- Both values are absolute paths. The two directories must be different. The
  agent refuses to start when both resolve to the same path.
- With no `data_dir` and no explicit value the directories are empty and
  dynamic host volumes are unavailable on that client. A dev agent has no
  `data_dir`, so set the keys to use volumes with it.
- A change takes effect after an agent restart. A reload does not apply it.
  A reload (SIGHUP) does rescan the plugin directory at once, so a plugin
  added, removed or fixed there is advertised or withdrawn without waiting for
  the next periodic pass, which runs every 60 seconds.
- The built-in `mkdir` plugin is advertised only when the volumes directory is
  set. Clients on Windows advertise no plugin at all.
- The `integration/config/client-host-volumes.hcl` file in the repository is a
  worked example.

## Upgrade from 0.1.1

The rolling procedure of the [runbook](runbook.md#upgrade-wander)
applies. Two points are specific to dynamic host volumes.

1. **Upgrade the binary before the configuration keys.** A 0.1.1 agent rejects
   `host_volumes_dir` and `host_volume_plugin_dir` as unexpected keys. Replace
   the executable first. Add the keys in the same restart or a later one, never
   to an agent that still runs 0.1.1. The keys are optional when the client
   has a `data_dir`, because the defaults apply.
2. **Writes are refused until every server runs 0.1.2.** While any server of
   the region, alive or failed, runs an older version, every create, register,
   update, delete and deregister is refused with HTTP 503 and the text
   `dynamic host volumes need every server to run Wander 0.1.2 or later`. No
   record is left behind. Reads work. A job with a `sticky = true` volume
   request is refused in the same way, with the text `sticky volumes need
   every server to run Wander 0.1.2 or later`; other jobs register as before.
   Upgrade the followers first, then the leader, and check that every server
   reports the `wander_version` serf tag before the first write.

Other points of the order:

- Apply ACL policies that list a `host-volume-*` capability only after every
  server runs 0.1.2. An older server rejects them as invalid.
- A client that still runs 0.1.1 advertises no plugin. A create that can only
  land on such clients is recorded as `failed` with a description such as
  `no_eligible_node: plugin_unhealthy=3`. It succeeds once the clients are
  upgraded and fingerprinted.
- Jobs that are running keep running through the upgrade of servers and
  clients. `TestUpgrade_Rolling` rehearses the whole sequence from the 0.1.1
  release.

## Downgrade limits

Plan as if a volume cannot be undone, because the state it leaves cannot be
read by an older binary.

- Dynamic host volumes use two new snapshot types, 29 for volumes and 30 for
  task group claims, and six new Raft log message types, 100 to 105. The last,
  105, deletes a claim.
- Once any volume or claim exists, every Raft snapshot contains types 29 and
  30. An older binary has no restorer for them. It refuses the whole snapshot
  with `Unrecognized snapshot type`, so it cannot start from that snapshot or
  install it from a leader. This affects all state, not only the volumes.
- The new log message types do not carry the flag that lets an older server
  skip an unknown entry. An older server that applies one stops in its apply
  path with a panic that begins `failed to apply request`. This is deliberate:
  skipping the entry would let the server diverge from the leader without a
  sign.
- A snapshot written before the feature restores unchanged on 0.1.2, with both
  tables empty.

To downgrade a cluster that has used dynamic host volumes, delete every volume
and claim first, then take a fresh snapshot:

```shell
wander volume claim list
wander volume claim delete -y CLAIM_ID
wander volume status -type host
wander volume delete -type host -y VOLUME_ID
wander volume deregister -type host -y VOLUME_ID
wander operator snapshot save after-volumes.snap
```

Use `delete` for a volume a plugin created and `deregister` for one that was
registered. The tests prove that an older binary refuses a snapshot with the
new types and that the new log types are not skippable. They do not replay
retained log entries on an older binary. Entries of types 100 to 105 stay in
the Raft log until compaction removes them, so rehearse a downgrade on a copy
of the data directories before doing it in production. Rolling back after the
first write is a disaster-recovery action, not the first step. See also
[Roll back](runbook.md#roll-back).

## Raft state warning

Wander writes new Raft records for dynamic host volumes and claims. Wander does
not import or convert Raft state or snapshots from later Nomad versions, and a
cluster that holds dynamic host volumes in another implementation cannot be
migrated by restoring its snapshot. The only Nomad release that is upgraded in place is
open-source Nomad 1.6.5, which has no dynamic host volumes. A cluster on a later
release is moved with [`wander operator migrate`](migrate-a-cluster.md). To bring directories
that already exist into Wander, register them as described below. Registering
records the path and never moves or changes the data.

## Migration runbook and rehearsal

Use this runbook to bring an existing directory under Wander and to check the
sequence on a disposable cluster first. The integration test
`TestRunbook_Rehearsal` in `integration/runbook_rehearsal_test.go` runs exactly
these steps on the three-client integration cluster. It reads this document and
fails if a specification, the job or a command line below differs from the
committed file or from what it runs. Every name, path and marker is synthetic.

The commands run on a client, in a directory that holds the files below, with
`WANDER_ADDR` and `WANDER_TOKEN` set. Replace `NODE_ID` in the specifications
with the ID of the node that holds the directory.

### 1. Make the directory

The pre-existing directory holds a marker:

```shell
mkdir -p /srv/rehearsal-data && echo rehearsal-marker > /srv/rehearsal-data/marker
```

### 2. Register it

Find the node ID:

```shell
wander node status -self -short
```

Save the specification as `rehearsal-volume.hcl`
(`integration/jobs/rehearsal-volume.hcl`):

```hcl
name      = "rehearsal-data"
type      = "host"
node_id   = "NODE_ID"
host_path = "/srv/rehearsal-data"

capability {
  access_mode     = "single-node-writer"
  attachment_mode = "file-system"
}
```

Register the volume and check that it is ready:

```shell
wander volume register rehearsal-volume.hcl
```

```shell
wander volume status -type host
```

### 3. Verify the marker from a job

Save the job as `rehearsal.wander.hcl` (`integration/jobs/rehearsal.wander.hcl`).
The task exits with an error unless the marker holds the expected text, so a
running allocation shows that the mount works:

```hcl
job "rehearsal" {
  datacenters = ["dc1"]

  group "app" {
    volume "data" {
      type            = "host"
      source          = "rehearsal-data"
      access_mode     = "single-node-writer"
      attachment_mode = "file-system"
    }

    restart {
      attempts = 0
      mode     = "fail"
    }

    task "check" {
      driver = "exec"

      config {
        command = "/bin/sh"
        args    = ["-c", "grep -qx rehearsal-marker /data/marker && echo marker-verified || exit 1; exec sleep 1000000"]
      }

      volume_mount {
        volume      = "data"
        destination = "/data"
      }

      resources {
        cpu    = 20
        memory = 32
      }
    }
  }
}
```

```shell
wander job run -detach rehearsal.wander.hcl
```

The `exec` driver mounts the volume with its chroot. The `raw_exec` driver
cannot mount volumes. Read the marker from inside the task:

```shell
wander alloc exec -job rehearsal cat /data/marker
```

### 4. Restart the client

Restart the agent of that client with the service manager, for example
`systemctl restart wander`. The rehearsal restarts the supervised agent of the
container. The rehearsal checks the volume and its marker after the restart,
not the allocation that was running before it.

### 5. Verify the marker again

Wait until the node advertises the volume again and the volume reads `ready`.
A volume may read `unavailable` for a few seconds while the client re-registers.
Then check the marker on the host:

```shell
cat /srv/rehearsal-data/marker
```

Run the job again so that a new allocation reads the marker. Stop the job and
run it once more:

```shell
wander job stop -detach rehearsal
```

```shell
wander job run -detach rehearsal.wander.hcl
```

The new allocation reaches `running` only when the task has found the marker.

### 6. Stop the job and deregister

Stop the job. Deregister removes the record only and keeps the directory. Set
`VOLUME_ID` to the ID shown by `wander volume status -type host`:

```shell
wander job stop -detach rehearsal
```

```shell
wander volume deregister -type host -y "$VOLUME_ID"
```

Check that the directory and its marker are unchanged:

```shell
cat /srv/rehearsal-data/marker
```

The output is `rehearsal-marker`. If the directory is gone, stop the rollout.

### 7. Delete a plugin-created volume

A volume that the `mkdir` plugin creates is removed together with its data.
Save the specification as `rehearsal-create.hcl`
(`integration/jobs/rehearsal-create.hcl`):

```hcl
name      = "rehearsal-disposable"
type      = "host"
plugin_id = "mkdir"
node_id   = "NODE_ID"

capability {
  access_mode     = "single-node-writer"
  attachment_mode = "file-system"
}
```

```shell
wander volume create rehearsal-create.hcl
```

Set `VOLUME_ID` to the ID of the new volume and check that its directory exists
under `host_volumes_dir`:

```shell
ls -d /var/lib/wander/host_volumes/"$VOLUME_ID"
```

Delete the volume. The directory and the record are removed:

```shell
wander volume delete -type host -y "$VOLUME_ID"
```

The same `ls` now fails.

The rehearsal does not restore a server snapshot. The snapshot round trip of
volumes and claims is covered by the state machine tests listed in the
provenance record.

## Create

A create asks a node to run a plugin and makes a directory. The specification
needs a name, a plugin and at least one capability. Print an example with
`wander volume init -type host`; add `-json` for JSON.

```shell
wander volume create -detach data-a.hcl
wander volume status -type host
```

Without `-detach` the command waits until the volume is ready or failed. With
`-verbose` it shows full information while it waits.

Through the API:

```shell
curl --request PUT \
  --header "X-Nomad-Token: $WANDER_TOKEN" \
  --data '{"Volume": {"Name": "data-a", "PluginID": "mkdir", "RequestedCapabilities": [{"AttachmentMode": "file-system", "AccessMode": "single-node-writer"}]}}' \
  "$WANDER_ADDR/v1/volume/host/create"
```

- With no `node_id` the servers choose a node by node pool, constraints and
  plugin health. When none fits, the reply is a normal one that carries the
  volume in state `failed` and a description such as
  `no_eligible_node: node_pool=3`.
- A create replies `ready` or `failed`, because the call returns after the
  client has answered.
- `capacity_min` and `capacity_max` are sent to the plugin. The `mkdir` plugin
  ignores them.
- The volume `Name` must be unused on that node, as a record or as a static
  volume. A clash is 400 `name_conflict`.

## Register

A register records a directory that already exists. It creates and changes
nothing on the node. The specification names the node and the absolute
`host_path`.

```shell
wander volume register rehearsal-volume.hcl
```

```shell
curl --request PUT \
  --header "X-Nomad-Token: $WANDER_TOKEN" \
  --data '{"Volume": {"Name": "data-b", "NodeID": "NODE_ID", "HostPath": "/srv/data-b", "RequestedCapabilities": [{"AttachmentMode": "file-system", "AccessMode": "single-node-writer"}]}}' \
  "$WANDER_ADDR/v1/volume/host/register"
```

The node must exist, be ready, eligible and not draining. The capacity of a
registered volume is 0, because the size is not known.

The client refuses a `host_path` that deleting another volume would remove,
with reason `invalid_path`: the `host_volumes_dir` itself, a directory inside
`host_volumes_dir` other than `<host_volumes_dir>/<volume ID>` of the volume
being registered, or a path inside the directory of a volume a plugin created.
Symlinks are resolved before the check.

A token with `host-volume-register` can otherwise name any directory on the
node, other than the file system root and the paths above. To limit
registration to chosen directories, set them on each client and restart it:

```hcl
client {
  host_volume_register_allowed_paths = ["/srv/volumes", "/mnt/data"]
}
```

A `host_path` must then be one of these directories or lie below one, with
symlinks resolved; other registrations are refused with reason `invalid_path`.
Volumes registered before the setting was added keep working. Each path is
absolute. Unset, the default, allows any path. Add the key only to an agent that
runs a release with the setting, because older releases refuse to start with a
key that they do not know.

## Update

An update is a create or register whose specification holds the ID of a ready
volume. There is no separate `update` command. Only the requested capacity
bounds, capabilities, constraints and parameters change, and only in the
record: the plugin is not called.

```shell
wander volume create data-a-updated.hcl
```

```shell
curl --request PUT \
  --header "X-Nomad-Token: $WANDER_TOKEN" \
  --data '{"Volume": {"ID": "VOLUME_ID", "Name": "data-a", "PluginID": "mkdir", "RequestedCapabilities": [{"AttachmentMode": "file-system", "AccessMode": "single-node-multi-writer"}]}}' \
  "$WANDER_ADDR/v1/volume/host/create"
```

The name, type, node, node pool, plugin and, for a registered volume, the host
path cannot change: a different value is 400 `immutable field <Name>`. A
volume that is not ready is 409 with its state. An update that changes nothing
writes nothing.

## Read and list

```shell
wander volume status -type host
wander volume status -node NODE_ID
wander volume status -node-pool POOL
wander volume status -type host -verbose VOLUME_ID
```

`-node` takes a full node ID and `-node-pool` a pool name. Both filter the
list on the server and imply `-type host`.

```shell
curl --header "X-Nomad-Token: $WANDER_TOKEN" "$WANDER_ADDR/v1/volumes?type=host"
curl --header "X-Nomad-Token: $WANDER_TOKEN" "$WANDER_ADDR/v1/volumes?type=host&node_id=NODE_ID&node_pool=POOL"
curl --header "X-Nomad-Token: $WANDER_TOKEN" "$WANDER_ADDR/v1/volume/host/VOLUME_ID"
```

The list leaves out the host path. A read of one volume returns it. The
volume states are `requested`, `pending`, `ready`, `unavailable`, `deleting`
and `failed`. A ready volume becomes `unavailable` when its node is down or
disconnected or no longer advertises it, and ready again when the node returns.

## Delete and deregister

A volume that a plugin created is deleted. A volume that was registered is
deregistered. Each call refuses the other kind with 400, so a registered
directory cannot be removed by mistake. A delete, or a create with the
built-in plugin, is also refused with reason `invalid_path` while a registered
volume lies inside the volume's directory. Versions 0.1.2 to 0.1.4 accepted
such registrations; deregister the registered volume, or move its data,
before deleting the other volume.

| Call | Volume | Effect on disk |
| --- | --- | --- |
| `wander volume delete -type host` | created by a plugin | The plugin deletes the directory and its data, then the record goes. |
| `wander volume deregister -type host` | registered | The record goes. The directory stays. |

```shell
wander volume delete -type host -y VOLUME_ID
wander volume deregister -type host -y VOLUME_ID
```

```shell
curl --request DELETE --header "X-Nomad-Token: $WANDER_TOKEN" \
  "$WANDER_ADDR/v1/volume/host/VOLUME_ID/delete"
curl --request DELETE --header "X-Nomad-Token: $WANDER_TOKEN" \
  "$WANDER_ADDR/v1/volume/host/VOLUME_ID/deregister"
```

- The argument is an ID or an ID prefix on the command line. The API takes the
  full ID.
- Without `-y` the command asks for confirmation on a terminal and refuses
  without one.
- A volume that a non-terminal allocation uses is refused with 409
  `volume in use`. A volume that a task group claim names is refused with 409
  `volume has a task group claim; delete the claim first`.
- When the node is down, disconnected or unknown, add `-force` (API
  `?force=true`) to remove the record without a call to the node. The
  directory is then left behind and shows up as an orphan if the node returns.
  Force on a ready node is 400.
- A rejection by the client leaves the volume in state `deleting` and returns
  502. Repeat the call to finish it. The leader also retries deleting volumes.

## Claims

A job whose `volume` block sets `sticky = true` gets a claim that binds its
task group to the volume, so that a replacement allocation lands on the same
node and volume. A claim blocks the delete of its volume until it is deleted.

```shell
wander volume claim list -job example
wander volume claim delete -y CLAIM_ID
```

```shell
curl --header "X-Nomad-Token: $WANDER_TOKEN" \
  "$WANDER_ADDR/v1/volumes/claims?job_id=example"
curl --request DELETE --header "X-Nomad-Token: $WANDER_TOKEN" \
  "$WANDER_ADDR/v1/volumes/claim/CLAIM_ID"
```

`volume claim list` also takes `-group`, `-volume-name` and `-verbose`. A claim
is removed when its job is purged or garbage collected. Stopping the job keeps
the claim, so a stopped job still blocks the delete of its volume. Deleting a
claim lets the allocation move on its next reschedule.

## Orphans

An orphan is a volume that a node advertises and the servers hold no record of,
for example after a forced delete of a down node or a snapshot restore. Nothing
removes an orphan automatically, because it can hold real data.

```shell
wander volume orphan list
wander volume orphan delete -mode=forget -y NODE_ID VOLUME_ID
wander volume orphan delete -mode=delete -y NODE_ID VOLUME_ID
```

```shell
curl --header "X-Nomad-Token: $WANDER_TOKEN" \
  "$WANDER_ADDR/v1/volumes/host/orphans?node_id=NODE_ID"
curl --request DELETE --header "X-Nomad-Token: $WANDER_TOKEN" \
  "$WANDER_ADDR/v1/volume/host/orphan/NODE_ID/VOLUME_ID?mode=forget"
```

- `forget` drops the client's record and keeps the directory.
- `delete` runs the plugin delete and removes the data. It refuses a registered
  orphan with 400, and the mode is required.
- Both IDs are full IDs. A volume that has a record is not an orphan and is
  409. A volume that an allocation mounts is 409 `volume in use`.

## Plugins

The `mkdir` plugin is built into every client on Linux and macOS. It creates
`<host_volumes_dir>/<volume ID>` and deletes it with its contents. Its
parameters are `mode` (octal, default `0700`), `uid` and `gid` (numbers,
default the agent's own). Unknown parameters are ignored.

An external plugin is an executable file in `host_volume_plugin_dir`. Its file
name is its ID: 1 to 64 characters from `A-Z a-z 0-9 . _ -`, not starting with a
dot. The ID `mkdir` is reserved. At most 32 files are run per pass.

The agent calls the plugin with its first argument as the operation, in an
empty environment apart from the variables below and a fixed `PATH`, as the
agent's user:

| Operation | Stdout | Limit |
| --- | --- | --- |
| `fingerprint` | One JSON object with a `version` string. Exit 0 means healthy. | 5 seconds, 1 KiB |
| `create` | One JSON object with `path` (absolute) and `bytes` (a number). | 60 seconds, 16 KiB |
| `delete` | Discarded. A repeat must succeed. | 60 seconds |

Variables set for create and delete: `DHV_OPERATION`, `DHV_VOLUMES_DIR`,
`DHV_PLUGIN_DIR`, `DHV_NAMESPACE`, `DHV_VOLUME_NAME`, `DHV_VOLUME_ID`,
`DHV_NODE_ID`, `DHV_NODE_POOL`, `DHV_PARAMETERS` (JSON), and for create
`DHV_CAPACITY_MIN_BYTES` and `DHV_CAPACITY_MAX_BYTES`. Delete also gets
`DHV_CREATED_PATH`. A plugin that fails exits non-zero and may print a JSON
object with an `error` string.

```shell
#!/bin/sh
case "$1" in
fingerprint) echo '{"version": "1.0.0"}' ;;
create)
  mkdir -p "$DHV_VOLUMES_DIR/$DHV_VOLUME_ID"
  printf '{"path": "%s/%s", "bytes": 0}\n' "$DHV_VOLUMES_DIR" "$DHV_VOLUME_ID"
  ;;
delete) rm -rf "$DHV_VOLUMES_DIR/$DHV_VOLUME_ID" ;;
esac
```

A client advertises each healthy plugin as the node attribute
`plugins.host_volume.version.<id>` and removes it when the plugin stops being
healthy, within a minute. Plugin output is limited, and a plugin that exceeds a
limit is killed. A plugin call is never retried by the agent.

## ACL capabilities

The five capabilities are namespace capabilities:

| Capability or shorthand | Grants |
| --- | --- |
| `host-volume-read` | Itself only. |
| `host-volume-delete` | Itself only. Needed for delete, deregister and orphan removal. With this capability alone, `wander volume delete` and `deregister` take the full volume ID and show no volume details. |
| `host-volume-create` | Itself and `host-volume-read`. |
| `host-volume-register` | Itself, `host-volume-create` and `host-volume-read`. |
| `host-volume-write` | All five. Needed to delete a claim. |
| `policy = "read"` | `host-volume-read`. |
| `policy = "write"` | `host-volume-write`, and therefore all five. |

```hcl
namespace "default" {
  capabilities = ["host-volume-create", "host-volume-read"]
}
```

A job that mounts a volume needs the existing `host_volume` capabilities
(`mount-readonly` or `mount-readwrite`) for the volume name. Node policies grant
none of the new capabilities. A token that lacks the capability in the request
namespace gets 403, and the call never reaches a client. The wildcard namespace
is accepted by the lists only, and returns only the namespaces the token can
read.

## Metrics

Names are shown as the telemetry layer reports them. In the Prometheus format
the dots become underscores. No label holds a volume name or ID, a host path, a
plugin parameter, a job ID, a node ID or error text.

| Metric | Type | Labels |
| --- | --- | --- |
| `nomad.host_volume.operation` | counter | `operation`, `outcome` |
| `nomad.host_volume.volumes` | gauge, leader only | `namespace`, `state` |
| `nomad.host_volume.claims` | gauge, leader only | `namespace` |
| `nomad.host_volume.reconcile` | counter | `outcome` |
| `nomad.host_volume.plan_rejected` | counter | `reason` |
| `nomad.scheduler.host_volume_filtered` | counter | `reason` |
| `client.host_volume.plugin.duration` | sample (ms) | `plugin_id`, `operation` |
| `client.host_volume.plugin.operation` | counter | `plugin_id`, `operation`, `outcome` |
| `client.host_volume.plugins` | gauge | `state` |
| `client.host_volume.tombstones` | gauge | `kind` |

The server also times each host volume RPC under `nomad.host_volume.<rpc>`.
Read the gauges from the current leader. Every write path also writes one audit
log line with the actor, namespace, volume ID, operation and outcome, and no
token or host path.

## Troubleshooting

- **503 `dynamic host volumes need every server to run Wander 0.1.2 or later`.**
  A server of the region runs an older version or has no `wander_version` tag.
  Finish the server upgrade. Reads are not affected.
- **A create is `failed` with `no_eligible_node: plugin_unhealthy=N`.** No
  candidate client fingerprints the plugin. Check that the client runs 0.1.2,
  that `host_volumes_dir` or `data_dir` is set, and that an external plugin is
  executable, prints a valid `version`, and answers within five seconds. Look
  for the node attribute `plugins.host_volume.version.<id>` in
  `wander node status -verbose`.
- **`no_eligible_node` with `node_pool=` or `constraint=` counts.** The pool or
  the constraints leave no node. The counts are the nodes filtered for each
  reason.
- **A volume is `unavailable` after a client restart.** The client has not
  advertised it yet. It becomes ready again within seconds. If it stays,
  check that the directory exists and read the client log for the reason code.
- **A job stays pending with `missing compatible host volumes`.** The volume is
  not ready, not on a candidate node, lacks the capability the job asks for, or
  is held by another writer. A sticky job waits for its own node.
- **Delete is 400 `volume was registered, use deregister`, or deregister is 400
  `volume was created by a plugin, use delete`.** Use the call that matches
  the origin shown by `wander volume status -type host -verbose`.
- **Delete is 409 `volume in use` or a claim error.** Stop the allocations and
  delete the claim with `wander volume claim delete`.
- **Delete is 400 `force is needed to remove the volume`.** The node is down.
  Use `-force` and expect an orphan if the node returns.
- **The agent fails to start with `must be different directories`.** Set
  different paths for the two directory keys.
- **A client refuses a key with `unexpected keys`.** The binary on that client
  is 0.1.1. Upgrade the binary before the keys.

## Differences from Nomad

Wander follows the public interface of dynamic host volumes. These points
differ, and the provenance record lists each with its test:

- There is no policy engine. `PolicyOverride` and `-policy-override` are
  accepted and ignored, with a warning in the reply, and the `policy-override`
  capability is not required.
- A create replies `ready` or `failed`, not `pending`, because the call returns
  after the client has answered.
- Deregister and `force` are Wander additions. Only the paths
  `/v1/volume/host/:id/delete` and `/v1/volume/host/:id/deregister` are served;
  the bare ID path is 405.
- There is no read of a single claim: the claim list with `claim_id` is the
  only read. There is no `volume update` command and no update method in the
  Go client: an update is a create or register with an ID.
- A caller cannot choose the ID of a new volume. The server assigns a UUID.
- `namespace=*` is accepted by lists only and is 400 for a read of one volume
  and for every write.
- A node ID that is not a well-formed UUID is 400 `node_not_found`.
- `capacity` in a specification is sent and ignored. A registered volume has
  capacity 0.
- Unknown fields in a request body are accepted, ignored and named in the
  reply warnings.
- The built-in plugin does not run on Windows, and external plugins are not
  discovered there.
- Raft state of dynamic host volumes written by another implementation is not
  read. See the [Raft state warning](#raft-state-warning).
