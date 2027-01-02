// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package conformance

import _ "embed"

// defaultJob is the job the kit sends when the caller named none: a service
// job with one group and one task, in the shape a server sends it.
//
// That shape matters more than the content. A server marshals the job it
// holds, which carries every field of the release it runs, including the ones
// nobody set: a field with no value is sent as null, not left out. A
// controller that asks whether a key is present, or adds under a parent that
// turned out to be null, works against a job the kit made up and fails against
// a real one, so the kit sends what a server sends.
//
// It was generated from the server's own job type and should be regenerated
// when that type gains fields, which is why it is a document rather than a
// literal built here.
//
//go:embed defaultjob.json
var defaultJob []byte
