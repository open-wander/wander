// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package components

import (
	"context"
	"strings"
	"testing"

	"github.com/shoenig/test/must"
)

func TestHeaderRegionSelectEscapesName(t *testing.T) {
	cases := []struct{ region, want string }{
		{"us-east-1", "/api/region/select?region=us-east-1"},
		{"a b&ns=c#d", "/api/region/select?region=a+b%26ns%3Dc%23d"},
	}
	for _, tc := range cases {
		t.Run(tc.region, func(t *testing.T) {
			var out strings.Builder
			must.NoError(t, Header(HeaderProps{
				AvailableRegions: []RegionInfo{{Name: tc.region}, {Name: "global"}},
			}).Render(context.Background(), &out))
			must.StrContains(t, out.String(), `hx-post="`+tc.want+`"`)
		})
	}
}
