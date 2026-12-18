// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package jobspec2

import (
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestParseWithUnknownFields(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		path     string
		src      string
		warnings []string
	}{
		{
			name: "no unknown fields",
			src: `
job "example" {
  datacenters = ["dc1"]
  group "web" {
    task "app" {
      driver = "docker"
      config {
        image = "redis"
        anything_goes {
          here = true
        }
      }
    }
  }
}`,
		},
		{
			name: "top level attribute",
			src: `
job "example" {
  foo = "bar"
  group "web" {
    task "app" {
      driver = "docker"
    }
  }
}`,
			warnings: []string{`job: unknown field "foo"`},
		},
		{
			name: "top level block",
			src: `
job "example" {
  foo {
    bar = 1
  }
  group "web" {
    task "app" {
      driver = "docker"
    }
  }
}`,
			warnings: []string{`job: unknown field "foo"`},
		},
		{
			name: "group attribute and labelled block",
			src: `
job "example" {
  group "web" {
    foo = 1
    bar "baz" {
      qux = true
    }
    task "app" {
      driver = "docker"
    }
  }
}`,
			warnings: []string{
				`group "web": unknown field "bar"`,
				`group "web": unknown field "foo"`,
			},
		},
		{
			name: "task attribute",
			src: `
job "example" {
  group "web" {
    task "app" {
      driver = "docker"
      foo    = "bar"
    }
  }
}`,
			warnings: []string{`group "web" -> task "app": unknown field "foo"`},
		},
		{
			name: "nested task block",
			src: `
job "example" {
  group "web" {
    task "app" {
      driver = "docker"
      resources {
        cpu = 100
        foo = 1
      }
    }
  }
}`,
			warnings: []string{`group "web" -> task "app" -> resources: unknown field "foo"`},
		},
		{
			name: "labelled network port",
			src: `
job "example" {
  group "web" {
    network {
      port "http" {
        to  = 8080
        foo = "bar"
      }
    }
    task "app" {
      driver = "docker"
    }
  }
}`,
			warnings: []string{`group "web" -> network -> port "http": unknown field "foo"`},
		},
		{
			name: "constraint decoded by its own spec",
			src: `
job "example" {
  group "web" {
    constraint {
      attribute = "${attr.kernel.name}"
      value     = "linux"
      foo       = "bar"
    }
    task "app" {
      driver = "docker"
    }
  }
}`,
			warnings: []string{`group "web" -> constraint: unknown field "foo"`},
		},
		{
			name: "dynamic block content",
			src: `
job "example" {
  group "web" {
    network {
      dynamic "port" {
        for_each = ["http", "https"]
        labels   = [port.value]
        content {
          foo = port.value
        }
      }
    }
    task "app" {
      driver = "docker"
    }
  }
}`,
			warnings: []string{`group "web" -> network -> port: unknown field "foo"`},
		},
		{
			name: "same field in two groups",
			src: `
job "example" {
  group "a" {
    foo = 1
    task "app" {
      driver = "docker"
    }
  }
  group "b" {
    foo = 1
    task "app" {
      driver = "docker"
    }
  }
}`,
			warnings: []string{
				`group "a": unknown field "foo"`,
				`group "b": unknown field "foo"`,
			},
		},
		{
			name: "HCL JSON syntax",
			path: "input.json",
			src: `{
  "job": {
    "example": {
      "foo": 1,
      "group": {
        "web": {
          "task": {
            "app": {
              "driver": "docker",
              "bar": true
            }
          }
        }
      }
    }
  }
}`,
			warnings: []string{
				`group "web" -> task "app": unknown field "bar"`,
				`job: unknown field "foo"`,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.path
			if path == "" {
				path = "input.hcl"
			}
			job, warnings, err := ParseWithUnknownFields(&ParseConfig{
				Path: path,
				Body: []byte(tc.src),
			})
			must.NoError(t, err)
			must.NotNil(t, job)
			must.Eq(t, "example", *job.ID)
			must.Eq(t, tc.warnings, warnings)
		})
	}
}

// Known content next to an unknown field must still be decoded, otherwise the
// job that registers would differ from the job the operator wrote.
func TestParseWithUnknownFields_KeepsKnownFields(t *testing.T) {
	ci.Parallel(t)

	src := `
job "example" {
  priority = 70
  foo      = "bar"
  group "web" {
    count = 3
    bar {}
    task "app" {
      driver = "docker"
      baz    = 1
      resources {
        cpu = 250
      }
    }
  }
}`
	job, warnings, err := ParseWithUnknownFields(&ParseConfig{Path: "input.hcl", Body: []byte(src)})
	must.NoError(t, err)
	must.Len(t, 3, warnings)
	must.Eq(t, 70, *job.Priority)
	must.Eq(t, 3, *job.TaskGroups[0].Count)
	must.Eq(t, "docker", job.TaskGroups[0].Tasks[0].Driver)
	must.Eq(t, 250, *job.TaskGroups[0].Tasks[0].Resources.CPU)
}

// Unknown fields are accepted only in the job; other errors still fail the
// parse, and ParseWithConfig keeps refusing unknown fields.
func TestParseWithUnknownFields_Errors(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name   string
		src    string
		strict bool
		errMsg string
	}{
		{
			name: "unknown attribute in variable block",
			src: `
variable "x" {
  foo = 1
}
job "example" {
  group "web" {
    task "app" {
      driver = "docker"
    }
  }
}`,
			errMsg: `Unsupported argument`,
		},
		{
			name: "wrong value type on known field",
			src: `
job "example" {
  priority = "high"
  foo      = 1
  group "web" {
    task "app" {
      driver = "docker"
    }
  }
}`,
			errMsg: `Unsuitable value type`,
		},
		{
			name:   "ParseWithConfig stays strict",
			strict: true,
			src: `
job "example" {
  group "web" {
    foo = 1
    task "app" {
      driver = "docker"
    }
  }
}`,
			errMsg: `Unsupported argument`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &ParseConfig{Path: "input.hcl", Body: []byte(tc.src)}
			var err error
			if tc.strict {
				_, err = ParseWithConfig(cfg)
			} else {
				_, _, err = ParseWithUnknownFields(cfg)
			}
			must.ErrorContains(t, err, tc.errMsg)
		})
	}
}

func TestUnknownFieldWarning(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		path  []string
		field string
		want  string
	}{
		{nil, "foo", `job: unknown field "foo"`},
		{[]string{`group "web"`}, "foo", `group "web": unknown field "foo"`},
		{[]string{`group "web"`, `task "app"`}, "foo", `group "web" -> task "app": unknown field "foo"`},
		{[]string{`group "web"`}, "a\"b", `group "web": unknown field "a\"b"`},
	}
	for _, tc := range cases {
		must.Eq(t, tc.want, UnknownFieldWarning(tc.path, tc.field))
	}
}
