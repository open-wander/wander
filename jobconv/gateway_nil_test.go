// SPDX-License-Identifier: MPL-2.0

package jobconv

import (
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// A null bind address is left for job validation to refuse.
func TestApiConnectGatewayProxyToStructs_NilBindAddress(t *testing.T) {
	ci.Parallel(t)

	got := apiConnectGatewayProxyToStructs(&api.ConsulGatewayProxy{
		EnvoyGatewayBindAddresses: map[string]*api.ConsulGatewayBindAddress{"wan": nil},
	})
	must.MapContainsKey(t, got.EnvoyGatewayBindAddresses, "wan")
	must.Nil(t, got.EnvoyGatewayBindAddresses["wan"])
}
