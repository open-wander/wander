// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package jobspec2

import (
	"testing"

	"github.com/shoenig/test/must"
)

func TestParse_UnsetUntypedVariable(t *testing.T) {
	cases := []struct {
		name string
		hcl  string
	}{
		{"unreferenced", `
variable "x" {}
job "j" {}`},
		{"attribute", `
variable "x" {}
job "j" { type = var.x }`},
		{"interpolated", `
variable "x" {}
job "j" { type = "a-${var.x}" }`},
		{"list", `
variable "x" {}
job "j" { datacenters = [var.x] }`},
		{"function", `
variable "x" {}
job "j" { type = upper(var.x) }`},
		{"for_each", `
variable "x" {}
job "j" {
  dynamic "group" {
    for_each = var.x
    labels   = [group.value]
    content {}
  }
}`},
		{"local", `
variable "x" {}
locals { y = var.x }
job "j" { type = local.y }`},
		{"for expression in local", `
variable "x" {}
locals { y = [for a in var.x : a] }
job "j" {}`},
		{"validation", `
variable "x" {
  validation {
    condition     = var.x != ""
    error_message = "x must be set."
  }
}
job "j" { type = var.x }`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseWithConfig(&ParseConfig{Path: "input.hcl", Body: []byte(tc.hcl)})
			must.ErrorContains(t, err, `Unset variable "x"`)
		})
	}
}
