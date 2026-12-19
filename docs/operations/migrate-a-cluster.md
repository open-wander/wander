# Migrate a Cluster to Wander

This guide covers `wander operator migrate`, which moves the configuration and
jobs of a cluster that cannot be upgraded in place to a new Wander cluster. It
covers what is moved, the encryption and signing of the export, the export
itself, the order of the pushes, host and CSI volumes, ACL tokens,
verification and clean-up.

A cluster on open-source Nomad 1.6.5 does not need this guide. It upgrades in
place with the rolling binary replacement in the
[operator runbook](runbook.md#migrate-from-nomad-165), which keeps the Raft
state, the node IDs, the ACL tokens and the running allocations.

## When to use it

Use `wander operator migrate` when the source cluster runs a release whose
state Wander cannot read, for example a later Nomad release. The tools build
a new cluster from the objects of the old one:

- `wander operator migrate keygen` creates a key pair to encrypt the export
  to, and with `-signing` a key to sign it with.
- `wander operator migrate export` reads the source through its public HTTP
  API and writes one encrypted file. It sends GET requests only and makes no
  change to the source.
- `wander operator migrate push` reads that file and creates the objects on
  the Wander cluster. It never contacts the source.

The target is a new Wander cluster with its servers and clients already
running. Allocations do not move: each job is registered on the target and its
allocations are placed there afresh. Both clusters can run side by side while
jobs move across one at a time.

## What is migrated

| Object | Exported | Pushed |
| --- | --- | --- |
| Namespaces | Yes | Created when missing. The `default` namespace is left as it is. |
| Node pools | Yes | Created when missing. The built-in `all` and `default` pools are never changed. |
| ACL policies | Yes | Created when missing. Reported as not created when ACLs are disabled on the target. |
| ACL roles | Yes | Created by name when missing. The target assigns new role IDs. A role whose policies are missing is not created. |
| ACL tokens | Listed only | Never created. |
| Variables | Yes, with values | Created when missing, with a check-and-set index of 0. |
| Host volume registrations | Yes | Registered when the source node ID is part of the target. |
| CSI volume registrations | Yes, without secrets | Registered once the plugin is healthy on the target. |
| CSI plugins | As jobs | Arrive with the jobs that run them. |
| Jobs | Yes, with the job file where the source kept one | Registered only when named with `-job`, or with `-jobs all`. |
| Periodic and dispatched child jobs | Skipped | Recreated by their parent job on the target. |

ACL tokens are never migrated. The export lists each token's name, type,
policies, roles, whether it is global and its expiry. Accessor IDs and secret
IDs are not read into the file. Push prints the list at the end of every run.

CSI volume secrets are not exported. The export lists the volumes that had
secrets, and push takes the secrets from a file given with
`-csi-secrets-file`.

An object that already exists on the target is reported as `present` and left
as it is. Push never deletes or overwrites an object. The one exception is a
selected job when `-update-jobs` is given.

## Tokens needed

- The export uses its own token, from a file given with `-source-token-file`
  or from the `WANDER_MIGRATE_SOURCE_TOKEN` environment variable. There is no
  flag that takes the token itself, because a token on the command line shows
  in the shell history and in the process list. The token file must not be
  readable by group or others (`chmod 600`); export refuses it otherwise.
  Surrounding whitespace in the file is removed. The file takes precedence
  over the environment variable. `WANDER_TOKEN` is not used for the source,
  so a token for one cluster is never sent to the other. The token is never
  printed. Every namespace the token can see is read. An object the token cannot read
  is listed under "Unreadable objects" with the reason, and the export goes
  on. A management token on the source gives a complete export.
- Push uses the normal client settings of the `wander` command:
  `-address`, `-token` or `WANDER_ADDR` and `WANDER_TOKEN`. When ACLs are
  enabled on the target, push needs a management token.

## Choose the encryption and the signing key

The export is always encrypted with [age](https://age-encryption.org). It is
never written to disk unencrypted. Two methods are available.

A key pair is the recommended method. On the machine that runs push, `keygen`
writes the private key with mode 0600 and prints the public key:

```shell
wander operator migrate keygen -out migrate-key.txt
```

The public key starts with `age1pq1`. It is a post-quantum hybrid key
(ML-KEM-768 with X25519). The export is encrypted to the public key, and push
needs the private key file. Keep the private key file on the machine that runs
push. An existing X25519 age key (`age1...`) is also accepted.

Encryption does not show who wrote a file: anyone who holds the public key,
which is meant to be shared, can encrypt a file to it. Push creates variables
and registers jobs from the file, so an export encrypted to a key pair must
also be signed. On the machine that runs export, create a signing key:

```shell
wander operator migrate keygen -signing -out migrate-sign.txt
```

`keygen -signing` writes an Ed25519 signing key with mode 0600, refuses to
overwrite an existing file, and prints the verify key:

```text
Signing key written to migrate-sign.txt (mode 0600). Keep it for the export.
Verify key: wander-verify1...
```

The verify key is public. It is `wander-verify1` followed by the 32-byte
Ed25519 public key and a 4-byte checksum (the first four bytes of SHA-256 over
the prefix and the key), in lowercase base32 without padding. The checksum
makes push refuse a verify key that was mistyped or cut short. Copy the verify
key to the machine that runs push over a channel you trust: whoever can
replace it can sign a file of their own. Keep the signing key file on the
machine that runs export. Export refuses a signing key file that group or
others can read.

The signature covers the whole content of the export, the manifest and every
object, and is bound to a fixed context string, so a signature made with the
key for any other purpose does not verify as an export signature. It is
stored inside the encryption and reveals nothing about the content. Ed25519
is not post-quantum. That is acceptable for the signature: unlike the
encryption, it cannot be stored now and broken later to read the file, and it
only has to hold until the push.

A passphrase is the alternative. Export asks for it twice on the terminal.
For scripted use, the passphrase is read from `-passphrase-file` or from the
`WANDER_MIGRATE_PASSPHRASE` environment variable. Push asks for it once. A
file encrypted to a passphrase can only be written by someone who knows the
passphrase, so its signature is optional. Give `-sign-key` to export to sign
it anyway.

Push reads from the file which method it was encrypted with, and asks only for
what the file needs. The rules for the signature are:

| File | Push without `-verify-key` | Push with `-verify-key` |
| --- | --- | --- |
| Encrypted to a key pair, signed | Refused | Accepted when the signature verifies |
| Encrypted to a key pair, unsigned | Refused | Refused |
| Encrypted to a passphrase, unsigned | Accepted | Refused |
| Encrypted to a passphrase, signed | Accepted, reported as not checked | Accepted when the signature verifies |

There is no option to skip the check. Push verifies the signature after it
decrypts the file and before it decodes the content or sends any request.

## Export the source cluster

Put the source token in a file that only you can read:

```shell
umask 077
cat > source-token.txt
<paste the management token of the source, then press Ctrl-D>
```

Run a dry run first. It reads the source, prints the counts and the list of
unreadable objects, and writes nothing:

```shell
wander operator migrate export -source-address https://source.example:4646 \
    -source-token-file source-token.txt -dry-run
```

Then write the export, encrypted to the public key from `keygen` and signed
with the signing key:

```shell
wander operator migrate export -source-address https://source.example:4646 \
    -source-token-file source-token.txt \
    -recipient age1pq1... -sign-key migrate-sign.txt -out cluster.age
```

Export refuses `-recipient` without `-sign-key`.

The output file must not exist. The file is written to a temporary file with
mode 0600 in the same directory and renamed into place once it is complete.

For a source that uses TLS, give `-source-ca-cert` or `-source-ca-path`, and
`-source-client-cert` with `-source-client-key` when the source requires
client certificates. `-source-address` must not carry a user name or password.

When the source has no TLS, the token and every variable value would cross
the network in clear text. Run the export on one of the source servers
instead, against its loopback address:

```shell
wander operator migrate export -source-address http://127.0.0.1:4646 \
    -source-token-file source-token.txt \
    -recipient age1pq1... -sign-key migrate-sign.txt -out cluster.age
```

Export reads the source's answers as untrusted. Names, paths and messages
from the source are printed with control characters escaped (for example
`\x1b` for the start of a terminal escape sequence and `\x0a` for a
newline), and a `|` in a name is printed as `\x7c`, so that a name cannot
change the terminal or add rows to a table. Push does the same for what it
prints from the file and from the target.

The summary lists the counts of each object type, the number of child jobs
skipped, the ACL tokens listed, the unreadable objects, and the CSI volumes
whose secrets must be supplied on push. Variable values, secrets, the token,
the signing key and the passphrase are never printed.

Delete the token file once the export is written.

### Size limits

Export and push hold the data in memory, so both have limits:

- Each response that export reads from the source is limited to 64 MiB,
  after decompression. The largest responses, the job list of a namespace and
  a single job with its job file, stay well below that. A larger response
  stops the export with an error that names the endpoint, for example
  `the source's response to /v1/jobs is larger than the 64 MiB limit`.
- The decrypted content of an export is limited to 512 MiB. Export refuses to
  write a larger file, and push refuses to read one, before it decodes
  anything or sends a request.

## Move the file

The export holds every variable value of the source in encrypted form. Treat
it as a secret until it is deleted.

- Copy it with `scp`, `rsync` over SSH, or another encrypted channel.
- Keep the private key file and the export apart: copy the export to the
  machine that holds the key, and leave the key where `keygen` wrote it.
- Do not attach the file to a ticket, a chat message or a repository.

Push checks the file in full before it sends the first request. A file that
fails to decrypt, that has been changed, or whose signature does not verify
with the verify key, is refused.

## Preview the push

Point the `wander` command at the target, keep the verify key in a shell
variable, and run a dry run:

```shell
export WANDER_ADDR=https://wander.example:4646
export WANDER_TOKEN=<management token of the target>
VERIFY=wander-verify1...
wander operator migrate push -identity migrate-key.txt -verify-key "$VERIFY" \
    -dry-run cluster.age
```

The first lines of the report show where the export came from and
`Signature = verified`.

A dry run sends GET requests only. It lists each object as `would create`,
`present`, `pending` or `not created`, with the reason for each object that
cannot be created. Add `-jobs all`, or `-job` for each job, to preview the job
registrations as well.

## Push in order

Push creates objects in this order: node pools, namespaces, ACL policies, ACL
roles, variables, host volume registrations, CSI volume registrations, and the
selected jobs. Each object finds what it refers to. Push can be run again at
any time, and an object already on the target is reported as `present`.

### 1. Push the infrastructure

```shell
wander operator migrate push -identity migrate-key.txt -verify-key "$VERIFY" cluster.age
```

Without `-job` or `-jobs`, no job is registered. This run creates the
namespaces, node pools, ACL policies and roles, variables and host volume
registrations. CSI volumes are reported as `pending` until their plugin is
healthy.

### 2. Push the CSI plugin jobs

CSI plugins run as jobs. Register the plugin jobs by name, then wait until
`wander plugin status` shows healthy nodes, and a healthy controller where the
plugin needs one:

```shell
wander operator migrate push -identity migrate-key.txt -verify-key "$VERIFY" \
    -job storage/csi-nodes -job storage/csi-controller cluster.age
wander plugin status
```

### 3. Push again for the pending CSI volumes

Run push again once the plugins are healthy. Supply the secrets of the volumes
that need them in an HCL or JSON file. The keys are `namespace/volume-id`, and
each value is a map of strings:

```hcl
"default/shared-data" = {
  username = "<user>"
  password = "<password>"
}
```

```shell
wander operator migrate push -identity migrate-key.txt -verify-key "$VERIFY" \
    -csi-secrets-file csi-secrets.hcl cluster.age
```

A volume that needs secrets and has none in the file is reported as
`not created`, with the key to add. Delete the secrets file after the push.

### 4. Push the other jobs by name

Move the remaining jobs one at a time, or in small groups, and check each one
before the next:

```shell
wander operator migrate push -identity migrate-key.txt -verify-key "$VERIFY" -job web cluster.age
wander operator migrate push -identity migrate-key.txt -verify-key "$VERIFY" -job team/cache cluster.age
```

Give a job as `namespace/name` when the name is used in more than one
namespace. `-jobs all` registers every job in the export.

Each job is registered from the job file it was submitted with, parsed with
the variables it was submitted with, where the source kept one. Otherwise it
is registered from the JSON job, and the report says why. Warnings that the
target returns for a job, such as fields Wander does not know, are printed
after the list.

A job that already exists on the target is reported as `present`. Give
`-update-jobs` to register it again from the export.

Stop each job on the source once it runs on the target, so the same workload
does not run twice.

## Host volumes and node IDs

A host volume registration adopts a directory that already exists on one
node, so it names that node's ID. New clients get new node IDs. Push registers
a host volume only when the source node ID is part of the target. Otherwise the
volume is reported as `not created`, with the source node ID.

For each such volume:

1. Copy the data to a directory on a client of the target.
2. Register the volume with `wander volume register` and a volume
   specification whose `node_id` is the new node ID and whose `host_path` is
   the directory. The [dynamic host volumes guide](dynamic-host-volumes.md)
   describes the specification.
3. Register the jobs that use the volume after it is registered.

## Recreate ACL tokens

Push ends with the list of tokens to create on the target, for example:

```text
ACL tokens to create on this cluster (none was created):
Name      Type        Policies  Roles   Global  Expiry
deployer  client      readonly  ops     true    2027-01-01T00:00:00Z
admin     management  <none>    <none>  false   never
```

Create each token on the target with the same policies and roles:

```shell
wander acl token create -name deployer -type client -policy readonly -role-name ops -global
```

Every token gets a new secret ID. Hand the new secrets to their users, and
revoke the old tokens when the source cluster is retired.

## Verify

Compare the target with the export summary and with the source:

```shell
wander namespace list
wander node pool list
wander acl policy list
wander acl role list
wander var list -namespace '*'
wander volume status
wander plugin status
wander job status -namespace '*'
```

- Every object in the last push report is `present`, except the jobs not yet
  moved.
- The summary line of a final push with no `-job` lists no `failed` objects.
  Push exits with status 1 when the target refused any object.
- Each moved job has healthy allocations on the target.
- An existing variable on the target is never overwritten. Push reports
  whether its keys differ from the export, and names the keys only.

## Delete the export and the keys

The export holds every variable value of the source. Delete it as soon as
the last push is done. When every job has moved and been verified, delete the
export, the private key file, the signing key file, any passphrase or token
file and the CSI secrets file from every machine that held them:

```shell
rm cluster.age migrate-key.txt migrate-sign.txt source-token.txt csi-secrets.hcl
```

Remove copies from backups and download folders as well. Once the private key
file is deleted, a remaining copy of an export encrypted to its public key can
no longer be decrypted.
