# PRD: Block-Device Dynamic Host Volumes

Status: research, drafted 2026-12-02 (task B.1).

Release target: open. Whether this lands before or after 1.0 is decided by
open question 8 of the 1.0 PRD (`prds/backlog/prd-wander-1.0.md`, pull request
#132). This PRD does not choose a release.

## 1. Introduction and Overview

Wander 0.1.2 ships dynamic host volumes backed by directories. Servers record
the volume in Raft, the scheduler places allocations on the node that holds it,
and the client bind-mounts the directory into the task. Volumes are made by a
host volume plugin, either the built-in `mkdir` plugin or an external
executable in `host_volume_plugin_dir`, or adopted in place by registration.

Some workloads need a raw block device rather than a directory: databases that
manage their own on-disk layout, storage engines that use direct I/O on a
device, and tools that format or inspect a disk themselves. Today Wander has no
way to give such a task a device through the dynamic host volume model:

- A job volume request with `attachment_mode = "block-device"` and
  `type = "host"` is rejected at job validation with
  `host volumes cannot have attachment mode block-device`
  (`nomad/structs/volumes.go`).
- A volume specification whose capability names `block-device` is rejected by
  `dynamicHostVolumeValidateModes` (`nomad/structs/dynamic_host_volume_validation.go`),
  because `DynamicHostVolumeAttachmentMode` has only the `file-system` value.
- The plugin protocol knows `fingerprint`, `create` and `delete` only, and a
  created volume is checked with `os.Stat` as a path that exists.
- The task runner's volume hook turns every host volume into a
  `drivers.MountConfig` bind mount (`client/allocrunner/taskrunner/volume_hook.go`).

The project owner decided on 2026-11-29 that Wander keeps rejecting
`block-device` at job validation until this feature exists (compatibility
contract row DHV-B-174, and DHV-B-129 in
`docs/compatibility/dynamic-host-volumes-provenance.md`). The observed upstream
binary accepts `block-device` at submission and never places it; Wander's
rejection differs on purpose.

This PRD defines what is needed to lift that rejection safely:

1. a plugin contract for creating, attaching, detaching and deleting block
   devices;
2. raw device exposure in the task drivers that can enforce device
   permissions;
3. scheduler, claim and feasibility rules for the `block-device` attachment
   mode;
4. security, upgrade gating, restart behaviour, observability and tests.

It is a research PRD. Where the right behaviour is not yet clear, the question
is listed in section 8 rather than decided here.

### Clean-room boundary

This feature follows `docs/plans/license-safe-parity-method.md` and the same
boundary as the dynamic host volume PRD (`prds/active/prd-dynamic-host-volumes.md`):

- Code in this repository (Nomad 1.6.5-derived and Wander's own) may be read
  and reused.
- Nomad source, tests, patches, changelogs and advisories from releases after
  1.6.5, and anything from Nomad Enterprise, must not be read or used.
- Public HashiCorp product documentation may be used only as interface
  evidence (field names, accepted values, what a user sees), recorded with a
  source ID and access date in the compatibility matrix, and never copied.
- All fixtures, examples and tests use synthetic names, IDs, paths and sizes.

### Inherited precedent in the 1.6.5 code

CSI volumes in the inherited code already have a `block-device` attachment
mode (`structs.CSIVolumeAttachmentModeBlockDevice` in `nomad/structs/csi.go`),
and `plugins/csi/plugin.go` maps it to the CSI block access type. On the
client, `csimanager` asks the node plugin to stage and publish the volume to a
target path and returns `MountInfo{Source: <target path>}`. `MountInfo` has an
`IsDevice` field, but nothing in the repository sets or reads it. The volume
hook (`prepareCSIVolumes`) then hands the target path to the driver as an
ordinary `MountConfig` bind mount.

So the inherited precedent bind-mounts a device node file into the task and
does not add a device cgroup rule. A bind-mounted device node is still subject
to the container's device cgroup, so an unprivileged task may see the node and
be refused when it opens it. This PRD does not copy that approach. It uses the
separate device path that already exists for device plugins:
`drivers.DeviceConfig{TaskPath, HostPath, Permissions}` in
`plugins/drivers/driver.go`, which the Docker driver turns into
`HostConfig.Devices` with `CgroupPermissions`, and which the shared executor
turns into libcontainer devices through `cmdDevices`
(`drivers/shared/executor/executor_linux.go`).

The CSI claim lifecycle (`CSIVolumeClaimStateTaken`, `NodeDetached`,
`ControllerDetached`, `ReadyToFree`, `Unpublishing`, driven by
`nomad/volumewatcher`) is a precedent for releasing an attachment when an
allocation stops. Dynamic host volumes are bound to one node and have no
controller, so the proposal below keeps the simpler per-volume model of 0.1.2
and lists per-allocation detach as an open question.

### Key terms

- **Block-device volume:** A dynamic host volume whose capabilities all use
  attachment mode `block-device`. Its path on the client is a block special
  file, not a directory.
- **Device path:** The absolute path of the block special file on the client,
  for example `/dev/mapper/vg0-data--a` or `/dev/loop7`.
- **Device number:** The major and minor number of the block device
  (`st_rdev`), recorded for diagnostics and identity checks.
- **Create:** Ask the plugin to provision the backing storage. The plugin may
  attach the device in the same call.
- **Attach:** Ask the plugin to make the device present on this node without
  changing its contents. Repeatable.
- **Detach:** Ask the plugin to remove the device from this node without
  destroying its contents. Repeatable.
- **Delete:** Ask the plugin to destroy the backing storage.
- **Raw device exposure:** Giving a task access to the device node through the
  driver's device mechanism and the device cgroup, as opposed to a bind mount.
- **Task device path:** The path at which the task sees the device, taken from
  the `volume_mount` `destination`.

## 2. Goals

- Accept `attachment_mode = "block-device"` for dynamic host volumes in the
  volume specification and in job volume requests, once every server of the
  region supports it.
- Define an executable plugin contract for block devices with create, attach,
  detach and delete operations that are idempotent and bounded in time and
  output.
- Allow an operator to register an existing block device in place without
  writing to it.
- Expose a block-device volume to Docker and exec tasks as a raw device with
  device cgroup permissions that match the request's read-only setting.
- Refuse placement on any driver that cannot enforce device permissions.
- Apply the existing claim, sticky and writer rules of 0.1.2 to block-device
  volumes, and record where block devices need stricter rules.
- Keep the device present across client restarts and keep running tasks
  running.
- Gate the feature on server and client versions in the same way as the 0.1.2
  dynamic host volume gate.
- Report attachment state, device path and device number through the API, CLI,
  UI, metrics and logs without leaking host paths to unauthorised users.
- Provide unit tests and Docker-based integration tests that use loop devices
  and need no private infrastructure.

## 3. User Stories

In the acceptance criteria, `V` stands for the first Wander version that ships
this feature. The version is not chosen here.

### US-001: Accept the block-device attachment mode in the volume model

**Description:** As an API or CLI user, I want to declare a dynamic host
volume with a block-device capability so that a plugin can create a device for
it.

**Acceptance Criteria:**

- [ ] `DynamicHostVolumeAttachmentMode` has the value `block-device`, and a
  capability `{AttachmentMode: "block-device", AccessMode: "single-node-writer"}`
  passes `DynamicHostVolumeCapability.Validate`.
- [ ] A volume whose capabilities mix `file-system` and `block-device` is
  rejected at create and register with an error that names both modes, and no
  Raft entry is written.
- [ ] A `block-device` capability with a `multi-node-*` access mode is rejected
  with the same text the 0.1.2 validator uses for multi-node modes.
- [ ] A synthetic block-device volume record round-trips through JSON,
  MessagePack, the state store and a snapshot with its attachment mode, device
  path and device number unchanged.
- [ ] Every existing `file-system` validation test, including DHV-T-607 and
  DHV-T-1418, still passes with its fixtures unchanged, apart from the
  `block-device` cases that this story moves from rejected to accepted.

### US-002: Accept block-device requests in a job

**Description:** As a job author, I want a `volume` block with
`type = "host"` and `attachment_mode = "block-device"` to validate so that my
task can be placed on a block-device volume.

**Acceptance Criteria:**

- [ ] With every server at `V` or later, `Job.Register` accepts a group volume
  `{type = "host", source = "blk-a", attachment_mode = "block-device", access_mode = "single-node-writer"}`.
- [ ] With any server of the region below `V`, the same submission is rejected
  with a fixed text that names the minimum version (proposed:
  `block-device host volumes need every server to run Wander V or later`), and
  no job version is written.
- [ ] A block-device request that sets `mount_options` is rejected with
  `block devices cannot have mount options`, the text already used for CSI.
- [ ] A `volume_mount` of a block-device request that sets
  `propagation_mode` to anything other than the default is rejected, and the
  error names the volume and the field.
- [ ] A `volume_mount` `destination` for a block-device request that is not
  absolute, not clean, or equal to `/` is rejected at validation.
- [ ] Validation runs before ACL checks, as DHV-T-1415 requires for the
  existing host volume texts.

### US-003: Declare block-device support in the plugin fingerprint

**Description:** As a plugin author, I want to state that my plugin handles
block devices so that Wander only sends block-device volumes to plugins that
can make them.

**Acceptance Criteria:**

- [ ] A synthetic plugin whose `fingerprint` prints
  `{"version": "1.0.0", "attachment_modes": ["block-device"]}` is advertised
  with block-device support on a Linux client (field name proposed; see open
  question 1).
- [ ] A plugin whose fingerprint has no attachment mode list is treated as
  `file-system` only, so every 0.1.2 plugin keeps its current behaviour
  without change.
- [ ] A list holding an unknown mode string, a non-string value or more than
  four entries makes the fingerprint invalid with a bounded diagnostic, and
  the plugin is not advertised.
- [ ] The built-in `mkdir` plugin never advertises `block-device`.
- [ ] A client on macOS or Windows never advertises block-device support for
  any plugin.
- [ ] Block-device support is visible as a node attribute next to
  `plugins.host_volume.version.<id>` (proposed:
  `plugins.host_volume.block_device.<id> = "true"`).

### US-004: Create a block-device volume through a plugin

**Description:** As an operator, I want a plugin to provision a block device
for a volume so that Wander can record and place it.

**Acceptance Criteria:**

- [ ] A create request for a volume with a `block-device` capability is sent
  only to a node whose plugin advertises block-device support; other nodes are
  counted in the `no_eligible_node` diagnostic under a new reason
  (proposed: `plugin_no_block_device`).
- [ ] The plugin is called with `create` and the existing `DHV_*` variables,
  plus `DHV_ATTACHMENT_MODE=block-device` (name proposed).
- [ ] A create that prints `{"path": "/dev/loopN", "bytes": 1073741824}`
  where the path is a block special file makes the volume `ready` with that
  path, the reported bytes and the device number.
- [ ] A create that returns a path to a directory, a regular file, a
  character device, a FIFO or a socket fails with reason `invalid_path`, and
  Wander then calls `delete` once to roll back, as 0.1.2 does for a failed
  file-system create.
- [ ] A repeated create with the same volume ID and the same request returns
  the same path and device number and does not provision a second device.
- [ ] Create stdout, stderr and time limits are the 0.1.2 limits
  (16 KiB, 4 KiB, 60 seconds) unless open question 6 changes them.

### US-005: Attach and detach a block-device volume on the client

**Description:** As an operator, I want Wander to make sure the device is
present when it is needed and released when the volume goes away, without the
data being touched.

**Acceptance Criteria:**

- [ ] On client restore, a plugin-created block-device volume is brought back
  with `attach`, not `create`, and the plugin receives
  `DHV_DEVICE_PATH` set to the last known device path (name proposed).
- [ ] `attach` that prints `{"path": "/dev/loopM"}` for a block special file
  makes the volume `ready` with that path, even when it differs from the path
  recorded at create (see open question 3 for the stable-path rule).
- [ ] `attach` repeated on a device that is already attached returns success
  and the same path, and the test plugin records that no second device was
  made.
- [ ] Before `delete`, Wander calls `detach` once. A `detach` on a device
  that is already detached returns success.
- [ ] `detach` is never called while a live allocation on the node mounts the
  volume; the call is refused with reason `volume_in_use` and the plugin is
  not run.
- [ ] Attach, detach, create and delete for one volume ID never run at the
  same time; the existing per-volume lock covers all four.
- [ ] An `attach` that fails or times out leaves the volume `unavailable`
  with the plugin's bounded error text, and the next reconcile pass retries
  it.

### US-006: Delete a block-device volume

**Description:** As an operator, I want to delete a block-device volume so
that its backing storage is destroyed and its record removed.

**Acceptance Criteria:**

- [ ] `wander volume delete -type host VOLUME_ID` on a ready, unused
  block-device volume runs `detach` then `delete`, and the record is removed
  after both return success.
- [ ] A `delete` repeated after success returns success, as the 0.1.2
  contract requires.
- [ ] Delete is refused with HTTP 409 `volume in use` while an allocation
  mounts the volume, and with a claim error while a sticky claim holds it,
  exactly as for a file-system volume.
- [ ] A failed `detach` stops the delete before `delete` is called, leaves
  the volume in `deleting`, and a later repeat of the delete retries from
  `detach`.
- [ ] `-force` on a down node removes the record without a client call and
  leaves an orphan if the node returns, as in 0.1.2.

### US-007: Register an existing block device

**Description:** As a migrating operator, I want to register a block device
that already exists on a node so that a job can use it without the device
being re-created or written.

**Acceptance Criteria:**

- [ ] Registering `{"HostPath": "/dev/loop7", "RequestedCapabilities": [{"AttachmentMode": "block-device", "AccessMode": "single-node-writer"}]}`
  for a node where that path is a block special file creates a ready record
  with the device number.
- [ ] Registration of a block-device capability on a path that is a directory,
  regular file or character device is refused with `invalid_path`, and no
  record is written.
- [ ] Registration opens the device for neither reading nor writing; a test
  without a plugin asserts that the first 4 KiB of a loop device are
  unchanged byte for byte after registration and restore.
- [ ] A registered block device is never passed to `attach`, `detach` or
  `delete`. Deregister drops the record only.
- [ ] On client restore a registered block device is checked with `Lstat` and
  the device type only; if it is missing the volume is `unavailable` with
  reason `missing_path`.

### US-008: Validate device paths on the client

**Description:** As a security administrator, I want the client to accept only
real block devices so that a plugin or a registration cannot hand a task some
other host file.

**Acceptance Criteria:**

- [ ] The path validator for block-device volumes accepts a path only when it
  passes the 0.1.2 `validatePath` rules and resolves to a block special file.
- [ ] A symbolic link is accepted or refused according to open question 3; the
  chosen rule has a table-driven test with a link to a block device, a link to
  a character device and a dangling link.
- [ ] `/dev/null`, `/dev/zero`, `/dev/mem` and `/dev/kmsg` (character devices)
  are each refused with `invalid_path`.
- [ ] Before each task start, the client re-resolves the device path and
  compares the device number with the one recorded at attach; the behaviour on
  a mismatch follows open question 4 and is tested.
- [ ] Device paths are never written to metric labels.

### US-009: Schedule block-device requests

**Description:** As a job author, I want my block-device request placed only
where the device and a capable driver exist.

**Acceptance Criteria:**

- [ ] A group requesting `blk-a` with `attachment_mode = "block-device"` is
  feasible only on a node with a ready dynamic volume named `blk-a` whose
  capabilities include the effective mode pair, using the existing
  `DynamicHostVolumeUsableBy` exact-pair rule.
- [ ] The same request is infeasible on a node that offers `blk-a` only as a
  static `host_volume` from the client configuration, and the node is filtered
  with a fixed reason (proposed:
  `host volume blk-a is not a block-device volume`).
- [ ] A `file-system` request is infeasible on a block-device volume of the
  same name, filtered with `dynamic host volume blk-a has no matching capability`.
- [ ] A node is infeasible when any task that mounts the block-device volume
  uses a driver that does not advertise raw device support on that node.
- [ ] The plan applier re-checks at apply time that the volume is ready and on
  the planned node, as DHV-B-174 already requires for file-system volumes.
- [ ] Filter reasons name the requested source only, never a device path,
  device number or volume ID.

### US-010: Apply claim and writer rules to block devices

**Description:** As a stateful job author, I want the 0.1.2 writer and sticky
rules to hold for a block device so that two writers cannot corrupt it.

**Acceptance Criteria:**

- [ ] With a `single-node-single-writer` capability, a second read/write user
  of the same volume is refused while the first is live, using the existing
  `DynamicHostVolumeWriterConflict` rule.
- [ ] With `single-node-single-writer`, any number of read-only users are
  placed beside one another when no writer is live.
- [ ] A `single-node-reader-only` request is placed only when `read_only` is
  true, and the task receives the device with read permission only.
- [ ] The behaviour of two `single-node-writer` or `single-node-multi-writer`
  users of one block device follows open question 5; whichever rule is chosen
  has a scheduler test with two concurrent evaluations.
- [ ] A sticky group creates one claim per block-device volume, a replacement
  allocation is placed on the claimed volume, and the claim blocks delete
  until it is deleted, as for file-system volumes.
- [ ] An allocation holding the writer slot of a block-device volume is never
  preempted for another writer of that volume (owner decision of 2026-11-22
  applies unchanged).

### US-011: Expose a block device to Docker tasks

**Description:** As a job author using the Docker driver, I want the device to
appear in my container at the destination I chose, with the access I asked
for.

**Acceptance Criteria:**

- [ ] A task with `volume_mount { volume = "blk", destination = "/dev/xvdb" }`
  on a read/write request starts with a container whose `HostConfig.Devices`
  holds `{PathOnHost: <device path>, PathInContainer: "/dev/xvdb", CgroupPermissions: "rw"}`.
- [ ] A read-only request, or a `volume_mount` with `read_only = true`, gives
  `CgroupPermissions: "r"`, and a `dd` write to the device inside the
  container fails with a permission error.
- [ ] `m` (mknod) is never granted through a volume.
- [ ] The device is not added to `HostConfig.Binds` or `Mounts`.
- [ ] Devices from device plugins and from block-device volumes are both
  present when a task uses both; neither list overwrites the other.
- [ ] `allow_privileged` and `privileged = true` are not required, and a
  non-privileged container can read and write the device.

### US-012: Expose a block device to exec tasks

**Description:** As a job author using the exec driver, I want the device
created inside my task's chroot with the same permissions.

**Acceptance Criteria:**

- [ ] An exec task with the same `volume_mount` sees a block special file at
  `/dev/xvdb` inside its chroot with the device number of the host device.
- [ ] Under cgroups v1 and under cgroups v2, a read/write task can write a
  synthetic marker block to the device and read it back.
- [ ] A read-only task can read the device and a write fails with a
  permission error, under both cgroup versions.
- [ ] A task that does not mount the volume cannot open the device by its
  host device number, tested with `mknod` from a task that has the needed
  capability, under both cgroup versions.
- [ ] The `java` driver, which uses the same executor, has the same tests or
  is listed as not supported by open question 7.

### US-013: Refuse drivers that cannot enforce device permissions

**Description:** As a security administrator, I want block devices withheld
from drivers that cannot confine them.

**Acceptance Criteria:**

- [ ] A driver advertises raw device support through a new driver capability
  (name and transport in open question 7); a driver that does not set it is
  treated as not supporting raw devices.
- [ ] A `raw_exec` task that mounts a block-device volume is never placed,
  and the node filter reason names the driver and the volume source.
- [ ] A third-party driver built against the 1.6.5 plugin SDK, which cannot
  set the new capability, is treated as not supporting raw devices.
- [ ] If a block-device mount reaches the task runner for a driver without the
  capability (for example after a driver downgrade on the node), the task fails
  to start with a fixed error before the driver is called.

### US-014: Control who may use block devices

**Description:** As a security administrator, I want block-device access to be
granted on purpose, both in ACLs and on the client.

**Acceptance Criteria:**

- [ ] Creating or registering a block-device volume needs the same
  `host-volume-create` or `host-volume-register` namespace capability as a
  file-system volume, and fails with 403 without it.
- [ ] Submitting a job that mounts a block-device volume read/write needs
  `mount-readwrite` in the `host_volume` rule for the source; read-only needs
  `mount-readonly` or `mount-readwrite`.
- [ ] Whether a separate ACL capability is required for block devices follows
  open question 8; if one is added, the ACL allow and deny matrix covers it.
- [ ] Whether a client needs an explicit configuration setting to allow
  block-device volumes follows open question 9; if one is added, a client with
  it unset advertises no plugin block-device support and refuses block-device
  registration with a fixed reason.

### US-015: Survive client restart and node loss

**Description:** As an operator, I want block-device volumes and the tasks
using them to behave predictably when a client restarts or a node goes down.

**Acceptance Criteria:**

- [ ] After an agent restart with a Docker task still running, the task keeps
  running and keeps its device, whatever the result of the first restore, as
  the 2026-11-22 agent restart decision requires.
- [ ] After a host reboot, the plugin-created loop device is re-attached by
  `attach`, the volume returns to `ready`, and a new allocation reads the
  marker written before the reboot.
- [ ] The restore never calls `detach` or `delete`.
- [ ] When the node is down, the volume goes to `unavailable` and a sticky
  replacement waits for the node, as for a file-system volume. No other node
  is asked to attach the device.
- [ ] When the node returns, the volume returns to `ready` only after a
  successful `attach` or, for a registered device, a successful device check.

### US-016: Gate the feature during upgrades

**Description:** As a cluster operator, I want block-device volumes refused
until the cluster can handle them, and I want to know what blocks a downgrade.

**Acceptance Criteria:**

- [ ] With any server below `V`, every create, register or update whose
  capabilities include `block-device` is refused with HTTP 503 and a fixed text
  naming `V`, and no record is written. File-system volumes are unaffected.
- [ ] The server gate reuses the `wander_version` serf tag check of
  `nomad/dynamic_host_volume_raft.go` with a second minimum version.
- [ ] A client below `V` never advertises block-device plugin support, so a
  block-device create that could only land on such clients is recorded as
  `failed` with `no_eligible_node` and the new reason count.
- [ ] A 0.1.2 client that receives an allocation with a block-device request
  cannot be produced by the scheduler; a test with a mixed-version node set
  proves no such placement is made.
- [ ] The downgrade section of the operator guide states that block-device
  volumes and the jobs that use them must be removed before a downgrade below
  `V`, and why (see section 6.7).

### US-017: Observe block-device volumes

**Description:** As an operator, I want to see the state of each block device
and the outcome of every plugin call.

**Acceptance Criteria:**

- [ ] `wander volume status -type host -verbose VOLUME_ID` shows the
  attachment mode, the device path and the device number as `major:minor`
  when the token may read the volume.
- [ ] `client.host_volume.plugin.operation` and
  `client.host_volume.plugin.duration` record `attach` and `detach` as
  `operation` label values, and no new label holds a path, name or ID.
- [ ] `nomad.host_volume.volumes` can be split by attachment mode with a
  bounded label of two values (proposed label `attachment`).
- [ ] Each attach and detach writes one client log line with the volume ID,
  operation, outcome and reason code, and no parameter value.
- [ ] The UI volume detail page shows the attachment mode, and shows the
  device path only under the same rule as the host path today.
- [ ] `wander volume init -type host` output is unchanged, and the operator
  guide carries a block-device example instead.

### US-018: Test with loop devices

**Description:** As a maintainer, I want block-device behaviour tested on a
real kernel device without any private storage.

**Acceptance Criteria:**

- [ ] A synthetic test plugin under `integration/` creates a sparse backing
  file below the volumes directory, attaches it with `losetup --find --show`,
  returns the loop device path, and detaches and removes it on `detach` and
  `delete`.
- [ ] The Docker-based integration cluster runs a job that writes a marker to
  the device with `dd`, restarts the client, and reads the same marker from a
  new allocation.
- [ ] The integration suite skips the block-device tests with a clear message
  when `/dev/loop-control` is absent, and fails if it is present but a loop
  device cannot be attached.
- [ ] Every test detaches its loop devices in cleanup; a check after the suite
  finds no loop device whose backing file lies under the test's directory.
- [ ] Unit tests of path validation use an injected stat function so that
  they run on macOS and in unprivileged CI.

### US-019: Record provenance and update the contract

**Description:** As a maintainer, I want the change from "rejected" to
"supported" recorded so that the compatibility matrix stays truthful.

**Acceptance Criteria:**

- [ ] Rows DHV-B-129 and DHV-B-174 in
  `docs/compatibility/dynamic-host-volumes.json` are updated to describe the
  accepted `block-device` behaviour, and the 2026-11-29 rejection is kept in
  the provenance record as history.
- [ ] New rows cover the plugin fingerprint field, the attach and detach
  operations, the new environment variables, the driver exposure, the server
  gate and every new error text, each with a test ID.
- [ ] Every new row is marked as a Wander requirement unless it cites public
  interface evidence with a source ID; no row cites post-1.6.5 source,
  tests, patches or changelogs.

## 4. Functional Requirements

### Clean-room and privacy boundary

- **FR-1:** Work must follow `docs/plans/license-safe-parity-method.md` and
  the clean-room rules in section 1.
- **FR-2:** Fixtures, examples and tests must use synthetic names, IDs, device
  paths, sizes and parameters.

### Model and validation

- **FR-3:** `block-device` must be a valid dynamic host volume attachment mode
  for the capability block and for job volume requests of type `host`.
- **FR-4:** A volume's capabilities must all share one attachment mode.
- **FR-5:** `multi-node-*` access modes stay rejected for host volumes of
  either attachment mode.
- **FR-6:** Block-device requests must reject `mount_options` and a
  non-default `propagation_mode`.
- **FR-7:** Block-device acceptance in job validation and in volume writes
  must be refused until every server of the region runs `V` or later.

### Plugin contract

- **FR-8:** A plugin declares block-device support in its fingerprint output.
  A plugin that does not declare it is `file-system` only.
- **FR-9:** The protocol must have four operations for block-device volumes:
  `create`, `attach`, `detach` and `delete`, each called with the operation
  as the first argument and the 0.1.2 environment rules (empty environment,
  fixed `PATH`, allowlisted `DHV_*` variables).
- **FR-10:** `create` returns `path` and `bytes`; `attach` returns `path`;
  `detach` and `delete` return nothing on success. A failing call exits
  non-zero and may print a JSON object with an `error` string, as in 0.1.2.
- **FR-11:** Every operation must be idempotent for a volume ID: a repeat of
  a successful call succeeds and has no further effect.
- **FR-12:** Every operation must be bounded in time and output and must run
  under the per-volume lock.
- **FR-13:** Wander must call `detach` before `delete`, and must never call
  `detach` while a live allocation on the node mounts the volume.
- **FR-14:** Wander must never call `attach`, `detach` or `delete` for a
  registered block device.
- **FR-15:** Wander must not format, partition, read or write a block device
  itself.

### Client

- **FR-16:** Only Linux clients advertise block-device support.
- **FR-17:** A path returned by a plugin or given at registration must
  resolve to a block special file; anything else is `invalid_path`.
- **FR-18:** The client records the device number at attach and at
  registration, and reports it with the volume.
- **FR-19:** Restore brings plugin-created block-device volumes back with
  `attach`, and registered ones with a device check; it never detaches or
  deletes.
- **FR-20:** A running task keeps its device through an agent restart.
- **FR-21:** The node's host volume set must carry the attachment mode of
  each dynamic volume so that the volume hook can choose between a mount and a
  device.

### Drivers

- **FR-22:** The volume hook must turn a block-device volume mount into a
  `drivers.DeviceConfig` with `TaskPath` from the mount destination,
  `HostPath` from the current device path, and `Permissions` `rw` or `r`.
- **FR-23:** Device lists from device plugins and from volumes must be merged,
  not overwritten, before they reach the driver.
- **FR-24:** The Docker driver must pass volume devices through
  `HostConfig.Devices` with cgroup permissions and must not bind-mount them.
- **FR-25:** The exec driver must create the device node in the task and add
  a device cgroup allow rule for exactly that device number and permission,
  under cgroups v1 and v2.
- **FR-26:** Drivers must declare raw device support explicitly; drivers that
  do not, including `raw_exec`, never receive a block-device volume.

### Scheduling and claims

- **FR-27:** A block-device request is feasible only on a ready dynamic
  volume whose capabilities include the exact effective mode pair, on a node
  whose drivers for the mounting tasks support raw devices.
- **FR-28:** A block-device request is never feasible on a static host
  volume.
- **FR-29:** Writer conflict, sticky claim, preemption and apply-time checks
  of 0.1.2 apply unchanged, except where open question 5 decides otherwise.

### Security, observability and operations

- **FR-30:** ACL checks for volume writes and for mounting use the existing
  namespace and `host_volume` capabilities, extended only as open question 8
  decides.
- **FR-31:** Device paths follow the host path visibility rules of 0.1.2 in
  the API, CLI, UI and logs.
- **FR-32:** Metrics must cover attach and detach outcomes and durations and
  the count of block-device volumes by state, with bounded labels only.
- **FR-33:** The operator guide must document the plugin contract, a worked
  loop-device plugin, the driver support table, the version gate and the
  downgrade limits.

### Testing

- **FR-34:** Tests are written before implementation for each story.
- **FR-35:** Security-critical tests (path type checks, device cgroup
  permissions, driver refusal, ACLs, writer conflicts) must be mutation
  tested.
- **FR-36:** Integration tests must use loop devices on the Docker-based
  cluster and clean up every device they attach.

## 5. Non-Goals

- Formatting, partitioning or creating a filesystem on a device. A plugin
  that wants a filesystem can keep using `file-system` mode and return a
  mounted directory, which 0.1.2 already supports.
- Moving a block-device volume between nodes, or attaching one device to more
  than one node. A dynamic host volume belongs to one node; network storage
  that needs this is the domain of CSI.
- `multi-node-*` access modes.
- Changing CSI volumes, including the bind-mount handling of CSI
  `block-device` volumes described in section 1 (see open question 11).
- Block-device static `host_volume` blocks in the client configuration.
- Resize, snapshot or clone of a device.
- I/O throttling or weights for a device.
- Block-device volumes on macOS or Windows clients.
- A cloud-specific block storage plugin in the core repository.

## 6. Design and Technical Considerations

### 6.1 Plugin protocol sketch

All names below are proposals and are Wander requirements, not public
interface evidence. They extend the 0.1.2 protocol documented in
`docs/operations/dynamic-host-volumes.md#plugins` and implemented in
`client/hostvolume/operation.go`.

| Operation | When Wander calls it | Extra variables | Stdout on success | Proposed limit |
| --- | --- | --- | --- | --- |
| `fingerprint` | Discovery, every pass | none | `{"version": "...", "attachment_modes": ["block-device"]}` | 5 s, 1 KiB |
| `create` | Volume create | `DHV_ATTACHMENT_MODE` | `{"path": "/dev/...", "bytes": N}` | 60 s, 16 KiB |
| `attach` | Restore, and reconcile of an unavailable volume | `DHV_ATTACHMENT_MODE`, `DHV_DEVICE_PATH` | `{"path": "/dev/..."}` | 60 s, 16 KiB |
| `detach` | Before delete | `DHV_ATTACHMENT_MODE`, `DHV_DEVICE_PATH` | discarded | 60 s |
| `delete` | Volume delete, after detach | `DHV_ATTACHMENT_MODE`, `DHV_CREATED_PATH`, `DHV_DEVICE_PATH` | discarded | 60 s |

Points to settle during design:

- `create` may leave the device attached, and in practice usually will. The
  client treats a successful create as attached.
- `attach` may return a different device path from create. Loop devices and
  some kernel device names are not stable across reboots, so a strict "same
  path" rule like the 0.1.2 `path_changed` reason would make every reboot an
  outage. The device number is what the task sees, so the identity check is on
  the resolved device, and the change of path is logged.
- 0.1.2 re-runs `create` on restore for plugin-created volumes and relies on
  create being idempotent. For block devices, restore calls `attach` instead,
  so that a plugin never risks provisioning on restore.
- `delete` receives `DHV_DEVICE_PATH` so that a plugin that cannot find its
  backing store from the volume ID alone still can.
- A plugin that advertises both modes receives `DHV_ATTACHMENT_MODE` on
  every call, so it can branch.

### 6.2 Client data flow

1. The manager (`client/hostvolume/manager.go`) stores the attachment mode,
   current device path and device number in the client volume record
   (`client/hostvolume/state`). The record schema version must change, and a
   0.1.2 client state file must load with every volume as `file-system`.
2. `ClientHostVolumeConfig` (`nomad/structs/volumes.go`) gains an attachment
   mode field with `hcl:"-"`, like `ID` and `Namespace`, so that the volume
   hook can branch. MessagePack decoding of an unknown field by an older
   server must be confirmed harmless in a test.
3. `volumeHook.prepareHostVolumes` splits the requested host volumes into
   mounts and devices. Devices go into the prestart response's `Devices`.
4. `hookResources.setDevices` (`client/allocrunner/taskrunner/task_runner_hooks.go`)
   today replaces the list, and only the device hook sets it. It must merge
   the lists from the device hook and the volume hook, and a test must cover a
   task that uses a device plugin and a block-device volume.
5. The driver receives `TaskConfig.Devices`.

### 6.3 Driver exposure

| Driver | Mechanism today | Proposal | Status |
| --- | --- | --- | --- |
| `docker` | `HostConfig.Devices` from `task.Devices` with `CgroupPermissions` (`drivers/docker/driver.go`) | Reuse as is | Supported |
| `exec` | `cmdDevices` creates libcontainer devices from `command.Devices`; the cgroup rule list is filled from `specconv.AllowedDevices` only (`executor_linux.go`, `executor_universal_linux.go`) | Add an allow rule per volume device; prove under cgroups v1 and v2 | Supported once proven |
| `java` | Same executor as `exec` | Same as `exec` | Open question 7 |
| `raw_exec` | No isolation, `MountConfigSupportNone` | Never receives a device | Refused |
| `qemu` | `MountConfigSupportNone` | Out of scope; a raw drive for a VM is a separate feature | Refused |
| Third-party | No capability field in the 1.6.5 SDK | Refused unless it sets the new capability | Refused by default |

The 1.6.5 executor adds `specconv.AllowedDevices` rules to the cgroup and
does not add a rule for devices passed through `command.Devices`. Whether
libcontainer adds such a rule itself for the `configs.Device` entries it
creates must be established by a test before the exec design is fixed. If it
does not, an exec task would see the node and be refused on open. This is
the first spike of the implementation.

The driver capability needs a new field in `drivers.Capabilities` and in the
driver plugin protocol (`plugins/drivers/proto`). The scheduler needs to know
it per node, which today it learns only from driver fingerprint attributes.
Open question 7 covers the transport.

### 6.4 Scheduler

- `HostVolumeModes` already defaults the attachment mode to `file-system`;
  `block-device` passes through unchanged.
- `DynamicHostVolumeUsableBy` already matches the exact pair, so no change is
  needed for mode matching once the value is valid.
- The host volume checker in `scheduler/feasible.go` must refuse a
  block-device request on a static volume (today static volumes ignore modes,
  DHV-T-132), and must check the driver capability of every task that mounts
  the volume.
- The volume checker is not class-cached (DHV-B-173). The driver check must
  not be class-cached either unless the computed node class includes the new
  driver capability.

### 6.5 Writer rules on a raw device

In 0.1.2 only `single-node-single-writer` limits other users; two users of a
`single-node-writer` or `single-node-multi-writer` capability are placed side
by side. On a directory that is often harmless. On a raw device, two writers
without coordination will usually corrupt the data, but some software (for
example a clustered filesystem or an application that uses its own locking)
needs shared write access on purpose. Open question 5 asks whether to keep the
0.1.2 rules unchanged, to make `single-node-writer` exclusive for block
devices, or to refuse `single-node-multi-writer` for block devices.

### 6.6 Security model

Threats that need explicit design and tests:

- A plugin or a registration that returns a character device, a regular file
  or a device that the host itself uses (for example the root disk). Type
  checks cover the first two. The third needs a decision (open question 10).
- A symbolic link swapped between check and use. The client resolves the
  path once per task start, records the device number and passes the resolved
  path to the driver.
- A task gaining access to other devices through the volume path. Only the
  one device number is allowed in the cgroup, with `r` or `rw`, never `m`.
- A task with `CAP_SYS_ADMIN` or `CAP_MKNOD` creating other device nodes. The
  device cgroup still refuses them; the US-012 test proves it.
- A driver without device confinement (`raw_exec`) receiving the device. It
  is refused at placement and again at task start.
- A read-only request writing the device. The cgroup permission `r` is the
  enforcement; the `dd` tests in US-011 and US-012 prove it.
- Leaking a device path to a user who may not read the volume. The 0.1.2 host
  path visibility rules apply.
- Hostile or hanging plugins. The 0.1.2 time, output and environment bounds
  apply to `attach` and `detach`.

### 6.7 Upgrades and downgrades

The gate follows the 0.1.2 pattern in `nomad/dynamic_host_volume_raft.go`
(`minWanderVersionDynamicHostVolumes` and the `wander_version` serf tag), with
a second minimum version `V` for block-device writes and for job validation of
block-device requests.

Whether new Raft message types are needed is a design question. If the
attachment mode stays a string field in existing records, no new type is
needed, but then a server below `V` restoring a snapshot can read block-device
records and jobs. Its scheduler matches modes as strings and could place a
block-device job on a block-device volume, and a client below `V` would then
bind-mount the device node as if it were a directory. The downgrade rule is
therefore: delete every job that requests a block-device volume and every
block-device volume before downgrading below `V`. The design must choose
between documenting this rule and making older binaries refuse the state (for
example through a new snapshot type), and the operator guide must state the
choice.

### 6.8 Observability

- Volume API and CLI: attachment mode, device path, device number, last
  attach time and the reason code of the last failure.
- Node attributes: block-device support per plugin, raw device support per
  driver.
- Metrics: the existing names in `docs/operations/dynamic-host-volumes.md#metrics`
  with `attach` and `detach` as new `operation` values, and a bounded
  `attachment` label on the volume gauge. No new unbounded label.
- Logs and audit: one line per plugin call and per write, as in 0.1.2.
- Scheduler: new fixed filter reasons for "not a block-device volume" and
  "driver cannot take a raw device".

### 6.9 Test strategy

1. Validation tables: attachment modes on capabilities and requests, mixed
   modes, mount options, propagation, destinations, the version gate.
2. Path checks with an injected stat function: block, character, directory,
   regular file, FIFO, socket, symlink cases, device number changes.
3. Plugin runner tests with synthetic shell plugins for every operation:
   success, repeat, timeout, oversized output, malformed JSON, wrong path type.
4. Manager tests: restore uses `attach`, delete calls `detach` then `delete`,
   in-use refusal, per-volume lock across all four operations.
5. Volume hook tests: mount versus device split, permission strings, merge
   with device plugin devices.
6. Driver tests: Docker `HostConfig.Devices` content; exec cgroup rules under
   v1 and v2 (Linux, root).
7. Scheduler tests: feasibility with static and dynamic volumes, driver
   capability, writer conflicts with concurrent evaluations, sticky claims,
   mixed-version nodes.
8. Integration tests in `integration/` with a loop-device test plugin on the
   privileged client containers: write and read a marker, read-only refusal,
   client restart, delete. Loop devices are a host-wide kernel resource, so
   tests use unique backing files, detach in cleanup and check for leaks.
9. Upgrade test from the last release below `V`: block-device writes refused
   until every server is upgraded, then accepted.
10. Licence and privacy checks before each commit.

### 6.10 Proposed phases

1. Spike: exec device cgroup behaviour under v1 and v2 with a loop device.
2. Model, validation and the server gate.
3. Plugin protocol: fingerprint field, attach, detach, path type checks.
4. Client manager: restore with attach, delete with detach, registration of
   devices.
5. Volume hook and device merge; Docker exposure.
6. Exec exposure and driver capability.
7. Scheduler feasibility and writer rules.
8. Observability, CLI, UI.
9. Integration and upgrade tests, operator guide, compatibility matrix.

No phase may accept `block-device` from users before its validation, ACL,
path check and driver refusal tests pass.

## 7. Success Metrics

- A synthetic loop-device volume completes create, mount in Docker, write,
  client restart, read, detach and delete in the integration suite on Linux
  amd64 and arm64.
- The same volume is readable and writable from an exec task under cgroups v1
  and v2, and a read-only task cannot write it.
- A `raw_exec` task that requests a block-device volume is never placed.
- Scheduler stress tests never place two writers on a block-device volume
  where the chosen writer rule forbids it.
- After the integration suite, no loop device created by the suite remains
  attached.
- Existing file-system dynamic host volume, static host volume and CSI test
  suites pass unchanged.
- Every new compatibility matrix row has a passing test, and the licence
  review finds no post-1.6.5 material.

## 8. Open Questions

1. **Plugin declaration.** What is the fingerprint field that declares
   block-device support (`attachment_modes` is proposed), and should Wander
   align with a public upstream interface if one is documented for block
   devices? No public documentation of a block-device plugin contract has
   been reviewed for this PRD.
2. **Per-volume or per-allocation attach.** Should a device stay attached for
   the life of the volume on the node (proposed), or be attached at allocation
   start and detached when the last allocation using it stops, as CSI does
   with node publish and unpublish?
3. **Stable paths and symbolic links.** Should Wander accept a path that is a
   symbolic link to a block device (for example under `/dev/disk/by-id/`), and
   should `attach` be allowed to return a different path from `create`?
4. **Device number change.** If the device number at task start differs from
   the one recorded at attach, should the task fail to start, should the client
   re-run `attach`, or should it accept the new device and log the change?
5. **Writer rules.** Keep the 0.1.2 writer rules unchanged for block devices,
   make `single-node-writer` exclusive for block devices, or refuse
   `single-node-multi-writer` for block devices?
6. **Timeouts.** Are 60-second limits enough for `attach` and `detach` of
   network-backed devices, and should they be configurable per plugin?
7. **Driver capability.** What is the name of the new driver capability, how
   does the scheduler learn it per node (driver fingerprint attribute or a new
   field in the node's driver info), and is `java` in the first release?
8. **ACL.** Is the existing `host_volume` `mount-readwrite` and
   `mount-readonly` enough, or should raw device access need its own
   capability (for example `mount-block-device`)?
9. **Client opt-in.** Should a client need an explicit setting to allow
   block-device volumes, off by default, in the way the Docker driver needs
   `allow_privileged`?
10. **Host-used devices.** Should the client refuse a device that the host has
    mounted, or that is a parent or holder of a mounted device, and is that a
    hard refusal or a warning?
11. **CSI block devices.** The inherited CSI path bind-mounts a block device
    node without a device cgroup rule. Should that be investigated and fixed
    alongside this work, or tracked separately?
12. **Built-in plugin.** Should Wander ship a built-in block-device plugin
    (for example loop devices backed by files under `host_volumes_dir`), or
    only document an example plugin and keep the loop plugin test-only?
13. **Downgrade protection.** Document the downgrade rule only, or make
    binaries below `V` refuse state that holds block-device records?
14. **CI.** Do the CI runners used by Wander allow privileged containers with
    `/dev/loop-control`, or must the block-device integration tests run on a
    self-hosted runner?
15. **Release target.** Before or after 1.0, as asked by open question 8 of
    the 1.0 PRD.

## References

Repository material read for this PRD:

- `prds/active/prd-dynamic-host-volumes.md`
- `docs/operations/dynamic-host-volumes.md`
- `docs/compatibility/dynamic-host-volumes.json` (rows DHV-B-129, DHV-B-174)
  and `docs/compatibility/dynamic-host-volumes-provenance.md`
- `client/hostvolume/` (plugin runner, operations, manager, client state)
- `client/allocrunner/taskrunner/volume_hook.go`, `task_runner_hooks.go`
- `client/pluginmanager/csimanager/`, `plugins/csi/plugin.go`,
  `nomad/structs/csi.go`, `nomad/volumewatcher/`
- `nomad/structs/volumes.go`, `nomad/structs/dynamic_host_volume.go`,
  `nomad/structs/dynamic_host_volume_validation.go`,
  `nomad/dynamic_host_volume_raft.go`
- `plugins/drivers/driver.go`, `drivers/docker/driver.go`,
  `drivers/shared/executor/executor_linux.go`,
  `drivers/shared/executor/executor_universal_linux.go`,
  `drivers/rawexec/driver.go`
- `integration/README.md`, `integration/compose.yml`
- `prds/backlog/prd-wander-1.0.md` on the branch of pull request #132, open
  question 8

Public interface evidence: none was read for this PRD. The value name
`block-device` and the rule that a request's modes must match a capability
block are already recorded in the compatibility matrix under source `SRC-job`
(<https://developer.hashicorp.com/nomad/docs/job-specification/volume#parameters>,
accessed 2026-11-08). The upstream submission behaviour for `block-device` is
recorded as a black-box observation under `SRC-observe-scheduling`
(`docs/compatibility/dynamic-host-volumes-provenance.md#observation-scheduling`).
Every new name in this PRD is a Wander proposal.
