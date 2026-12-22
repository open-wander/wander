// SPDX-License-Identifier: MPL-2.0

package config

import (
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestClientTemplateConfig_IsEmpty_WaitBounds(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name   string
		config *ClientTemplateConfig
		empty  bool
	}{
		{"nil", nil, true},
		{"zero", &ClientTemplateConfig{}, true},
		{"empty wait bounds", &ClientTemplateConfig{WaitBounds: &WaitConfig{}}, true},
		{"wait bounds only", &ClientTemplateConfig{WaitBounds: &WaitConfig{Min: new(time.Second)}}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.empty, tc.config.IsEmpty())
		})
	}
}

func TestClientTemplateConfig_Merge(t *testing.T) {
	ci.Parallel(t)

	bounds := func() *WaitConfig { return &WaitConfig{Min: new(time.Second)} }

	cases := []struct {
		name     string
		a, b     *ClientTemplateConfig
		expected *ClientTemplateConfig
	}{
		{name: "both nil"},
		{
			name:     "nil receiver",
			b:        &ClientTemplateConfig{FunctionDenylist: []string{}},
			expected: &ClientTemplateConfig{FunctionDenylist: []string{}},
		},
		{
			name:     "nil argument",
			a:        &ClientTemplateConfig{FunctionDenylist: []string{"env"}},
			expected: &ClientTemplateConfig{FunctionDenylist: []string{"env"}},
		},
		{
			name:     "block replaces the earlier one but inherits its denylist",
			a:        &ClientTemplateConfig{DisableSandbox: true, FunctionDenylist: []string{"env"}, WaitBounds: bounds()},
			b:        &ClientTemplateConfig{UseClientConsulToken: true},
			expected: &ClientTemplateConfig{UseClientConsulToken: true, FunctionDenylist: []string{"env"}},
		},
		{
			name:     "inherited empty list stays empty rather than unset",
			a:        &ClientTemplateConfig{FunctionDenylist: []string{}},
			b:        &ClientTemplateConfig{DisableSandbox: true},
			expected: &ClientTemplateConfig{DisableSandbox: true, FunctionDenylist: []string{}},
		},
		{
			name:     "explicit empty list replaces",
			a:        &ClientTemplateConfig{FunctionDenylist: []string{"env"}},
			b:        &ClientTemplateConfig{FunctionDenylist: []string{}},
			expected: &ClientTemplateConfig{FunctionDenylist: []string{}},
		},
		{
			name:     "wait bounds only keeps everything else",
			a:        &ClientTemplateConfig{DisableSandbox: true, FunctionDenylist: []string{"env"}},
			b:        &ClientTemplateConfig{WaitBounds: bounds()},
			expected: &ClientTemplateConfig{DisableSandbox: true, FunctionDenylist: []string{"env"}, WaitBounds: bounds()},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, b := tc.a.Copy(), tc.b.Copy()

			got := tc.a.Merge(tc.b)
			must.Eq(t, tc.expected, got)
			if tc.expected != nil {
				must.Eq(t, tc.expected.FunctionDenylist == nil, got.FunctionDenylist == nil)
			}

			// Neither side may be changed, nor shared with the result.
			must.Eq(t, a, tc.a)
			must.Eq(t, b, tc.b)
			if got != nil {
				must.True(t, got != tc.a && got != tc.b)
				if len(got.FunctionDenylist) > 0 {
					got.FunctionDenylist[0] = "changed"
					must.Eq(t, a, tc.a)
					must.Eq(t, b, tc.b)
				}
			}
		})
	}
}

func TestWaitConfig_Validate_Message(t *testing.T) {
	ci.Parallel(t)

	err := (&WaitConfig{Min: new(10 * time.Second), Max: new(5 * time.Second)}).Validate()
	must.EqError(t, err, "wait config min 10s is greater than max 5s")
}
