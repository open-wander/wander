// SPDX-License-Identifier: MPL-2.0

package taskenv

import (
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// The client must survive an allocation whose job holds an empty bind address.
func TestInterpolateConnectGatewayProxy_NilBindAddress(t *testing.T) {
	ci.Parallel(t)

	proxy := &structs.ConsulGatewayProxy{
		EnvoyGatewayBindAddresses: map[string]*structs.ConsulGatewayBindAddress{
			"wan": nil,
			"lan": {Address: "1.2.3.4", Port: 80},
		},
	}
	interpolateConnectGatewayProxy(NewEmptyTaskEnv(), proxy)
	must.MapLen(t, 1, proxy.EnvoyGatewayBindAddresses)
	must.MapContainsKey(t, proxy.EnvoyGatewayBindAddresses, "lan")
}
