// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestConsulGatewayProxy_NilBindAddress(t *testing.T) {
	ci.Parallel(t)

	proxy := &ConsulGatewayProxy{
		ConnectTimeout: new(time.Second),
		EnvoyGatewayBindAddresses: map[string]*ConsulGatewayBindAddress{
			"wan": nil,
		},
	}
	must.ErrorContains(t, proxy.Validate(), `bind address "wan" must be set`)

	// A job stored before this was refused can still be compared.
	next := map[string]*ConsulGatewayBindAddress{"wan": {Address: "1.2.3.4", Port: 80}}
	must.NotNil(t, connectGatewayProxyEnvoyBindAddrsDiff(proxy.EnvoyGatewayBindAddresses, next, false))
	must.NotNil(t, connectGatewayProxyEnvoyBindAddrsDiff(next, proxy.EnvoyGatewayBindAddresses, false))
}
