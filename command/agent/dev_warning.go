// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"cmp"
	"net/netip"
	"strings"
)

// devExposureWarning returns the warning for a dev mode agent that others can
// reach, or "". Dev mode has ACLs and TLS off and enables raw_exec, and the
// usual mTLS warning is not shown for it.
func devExposureWarning(config *Config) string {
	if !config.DevMode || (config.ACL != nil && config.ACL.Enabled) {
		return ""
	}
	var http, rpc, serf string
	if config.Addresses != nil {
		http, rpc, serf = config.Addresses.HTTP, config.Addresses.RPC, config.Addresses.Serf
	}
	for _, addrs := range []string{http, rpc, serf} {
		if !loopbackOnly(cmp.Or(addrs, config.BindAddr)) {
			return "WARNING: this dev mode agent listens beyond the loopback interface without ACLs: anyone who can reach it can run jobs on this host"
		}
	}
	return ""
}

// loopbackOnly reports whether every address in the space-separated list is a
// loopback one. Anything that does not parse as such, a template included, is
// not.
func loopbackOnly(addrs string) bool {
	list := strings.Fields(addrs)
	for _, addr := range list {
		if ip, err := netip.ParseAddr(addr); addr != "localhost" && (err != nil || !ip.IsLoopback()) {
			return false
		}
	}
	return len(list) > 0
}
