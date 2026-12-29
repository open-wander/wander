# wander.admission.v1

The protocol a Wander server speaks to an external admission controller for
job writes. It ships as its own Go module so that a controller can implement
the protocol without depending on the Wander server.

```
go get github.com/open-wander/wander/admission
```

## What a controller does

A controller has one or both of two roles.

- **mutate** — Wander sends the job and the controller returns an
  [RFC 6902](https://www.rfc-editor.org/rfc/rfc6902) JSON patch against it. An
  empty patch means no change.
- **validate** — Wander sends the job and the controller returns violations and
  warnings. Any violation rejects the write.

Wander never asks a controller what to do; it asks what the controller thinks.
Policies — OPA, CEL, image signature checks, anything — live in the controller.

A patch has to be a plain RFC 6902 document. Each operation carries only `op`,
`path`, `from` and `value`, each at most once and spelled in lower case:
anything else is refused rather than ignored, because a key that differs only in
case would be read by Wander's check and by the library that applies the patch
differently. A patch is also refused if it is larger than the controller's
configured `max_message_size`, if it has more than 1,000 operations, or if
applying it would grow the job past that size — a `copy` whose source contains
its destination is the usual way that happens.

A controller is never sent a dispatched job's payload; the request carries its
size instead. The fields a patch may not reach are listed in
[the operator guide](../docs/operations/admission-controllers.md#what-a-controller-may-not-change).

## Writing one

Implement `proto.AdmissionServiceServer` and serve it:

```go
package main

import (
	"context"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
)

type controller struct{}

func (controller) Describe(context.Context, *proto.DescribeRequest) (*proto.DescribeResponse, error) {
	return &proto.DescribeResponse{
		Name:             "example",
		Version:          "0.1.0",
		ProtocolVersions: []uint32{admission.ProtocolVersion1},
		Roles:            []string{admission.RoleValidate},
		Operations:       []string{admission.OperationRegister, admission.OperationScale},
	}, nil
}

func (controller) Mutate(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
	return &proto.MutateResponse{}, nil
}

func (controller) Validate(_ context.Context, req *proto.ValidateRequest) (*proto.ValidateResponse, error) {
	// req.GetAdmission().GetJobJson() is the job as Wander api.Job JSON.
	return &proto.ValidateResponse{}, nil
}

func main() {
	admission.Serve(controller{}, hclog.Default())
}
```

`Serve` runs the controller as a plugin binary that a Wander server launches
and supervises. The service itself is a plain gRPC service with no go-plugin
handshake data and no broker callbacks, so the same implementation can later
serve a network listener unchanged.

## What a controller must get right

- **Concurrency.** A server calls a controller concurrently. Keep no state
  between calls.
- **Determinism.** A second `Mutate` over the controller's own output must
  return an empty patch. A controller that returns a different patch each time
  writes a new job version on every run of an unchanged job.
- **Unknown fields.** Build the patch by comparing the controller's own input
  and output. A job from a newer Wander carries fields the controller does not
  know, and a patch built that way leaves them alone. Answering with a whole
  document, or writing back a group or a task the controller decoded into its
  own types, would drop them.
- **The shape a server sends.** A server marshals the job it holds, so a field
  nobody set arrives as `null` rather than missing. Do not add a member to a
  map or a list that is `null`; add the field itself.
- **No stdout.** go-plugin uses stdout for its handshake. Anything written to
  stderr reaches the server log under the controller's configured name, line by
  line, sanitised, length capped and rate limited.

A controller also starts with an empty environment: it gets the handshake
variables and whatever the operator put in the controller's `env` block, and
nothing from the server's own environment. Anything a controller needs —
a configuration file path, an endpoint, a credential — has to be configured
for it. The server verifies the binary against its configured `sha256`,
executes its own copy of the file it hashed, and may run it as another user,
which is never root.

The `conformance` package checks all of those but the last two, along with the
protocol version negotiation. It calls the controller as a server does: the job
in the shape a server sends it, a request ID of its own per call, a deadline on
every call, and no `Mutate` call for the operations a server never mutates. It
cannot check the stdout rule: a controller that writes to stdout breaks
go-plugin's handshake, so it never reaches a client for the kit to call. It
cannot check the job's shape either, since that is what it sends rather than
what it asks for — but a controller that mishandles `null` fails the kit's own
job, which is a real one.

A run whose checks were all skipped fails rather than passes: a controller that
asked for no operation, or holds no role, has told the kit nothing.

```go
report, err := conformance.Run(ctx, client, conformance.Options{})
if err != nil {
	t.Fatal(err)
}
if err := report.Err(); err != nil {
	t.Fatal(err)
}
```

## What a controller sees

A controller receives the job, the stored version it replaces, and who is
asking: an ACL token's accessor ID, name, type, policies and roles; or a
workload identity's namespace, job, allocation and task; or that the caller was
anonymous or that ACLs are disabled. It never receives a secret ID, a JWT, or
the submitted Vault or Consul token.

It does see the rest of the job, including secrets in `env`, `template` data
and `meta`. A controller must be trusted like the server.

## Versioning

`Describe` negotiates: the server sends the protocol versions it speaks and the
controller reports the ones it speaks. A controller with no version in common
with the server is a configuration error — it never sees a job. Supporting
several versions at once lets a controller work across a Wander upgrade.

## A controller to try

`example/controller` is a complete controller in one file. What it does comes
from its environment, so one binary can pass everything through, refuse every
job, or return a patch:

```shell
go build -o /opt/wander/admission/example ./example/controller
sha256sum /opt/wander/admission/example
```

```hcl
controller "example" {
  plugin = "example"
  sha256 = "..."
  user   = "wander-admission"
  env = {
    WANDER_EXAMPLE_VIOLATION_CODE    = "example.refused"
    WANDER_EXAMPLE_VIOLATION_MESSAGE = "the example controller refuses every job"
  }
}
```

It is an example, not a policy engine: its verdict is the same whatever job it
is given. Its patch is not, because it may not be: a controller asked again
about its own output has to answer with an empty patch, so the example applies
`WANDER_EXAMPLE_PATCH` to the job it was given and returns it only when it
would change something. A real controller decides from the job, and has to pass
the same check. Wander's integration suite runs this one to rehearse the
recovery runbook.

## For operators

Configuring controllers, the pipeline order, the failure policy, the recovery
runbook and the security model are in the
[operator guide](../docs/operations/admission-controllers.md).
