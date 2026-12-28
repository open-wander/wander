// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"context"

	hclog "github.com/hashicorp/go-hclog"
	plugin "github.com/hashicorp/go-plugin"
	"github.com/open-wander/wander/admission/proto"
	"google.golang.org/grpc"
)

// PluginName is the name under which an admission controller is served. A
// server asks go-plugin for this name and nothing else, so a binary that also
// serves other plugin kinds is not confused for a controller.
const PluginName = "wander-admission"

// Handshake is the go-plugin handshake for admission controllers. It is
// Wander's own and is deliberately separate from the handshake that task
// driver and device plugins inherit, so a driver binary cannot be configured
// as an admission controller or the reverse.
//
// ProtocolVersion is the go-plugin wire version, not the version of
// wander.admission.v1: that one is negotiated with Describe, so a controller
// can support several at once.
var Handshake = plugin.HandshakeConfig{
	ProtocolVersion:  1,
	MagicCookieKey:   "WANDER_ADMISSION_PLUGIN_COOKIE",
	MagicCookieValue: "3d4f65410ad490fd47f741cb27a04492b6499418f7477d8aab1d044a16541499",
}

// GRPCPlugin exposes an admission controller over gRPC. The service is a plain
// gRPC service: it uses no go-plugin handshake data and no broker callbacks,
// so the same implementation serves a network listener unchanged.
type GRPCPlugin struct {
	plugin.NetRPCUnsupportedPlugin

	// Impl is the controller to serve. It is only read by the plugin side.
	Impl proto.AdmissionServiceServer
}

// GRPCServer registers the controller with the plugin's gRPC server.
func (p *GRPCPlugin) GRPCServer(_ *plugin.GRPCBroker, s *grpc.Server) error {
	proto.RegisterAdmissionServiceServer(s, p.Impl)
	return nil
}

// GRPCClient returns a client for a served controller.
func (p *GRPCPlugin) GRPCClient(_ context.Context, _ *plugin.GRPCBroker, c *grpc.ClientConn) (any, error) {
	return proto.NewAdmissionServiceClient(c), nil
}

// PluginMap is the plugin set a controller binary serves and a server asks
// for.
func PluginMap(impl proto.AdmissionServiceServer) map[string]plugin.Plugin {
	return map[string]plugin.Plugin{
		PluginName: &GRPCPlugin{Impl: impl},
	}
}

// MaxMessageSize is the largest message the plugin side of the protocol
// accepts or sends. The server bounds its own calls with the controller's
// configured max_message_size, which is the limit that matters; this one only
// has to be large enough not to be the one that bites first, because gRPC
// defaults to 4 MiB on the receiving side and a large job is bigger than that.
const MaxMessageSize = 256 * 1024 * 1024

// Serve runs a controller as a plugin binary. It does not return.
//
// A controller author's main function is this call and nothing else. The
// server calls the controller concurrently, so impl must be safe for
// concurrent use; it must also write nothing to stdout, which go-plugin uses
// for the handshake. Anything written to stderr reaches the server log under
// the controller's configured name, line by line and rate limited.
func Serve(impl proto.AdmissionServiceServer, logger hclog.Logger) {
	plugin.Serve(&plugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         PluginMap(impl),
		GRPCServer: func(opts []grpc.ServerOption) *grpc.Server {
			opts = append(opts,
				grpc.MaxRecvMsgSize(MaxMessageSize),
				grpc.MaxSendMsgSize(MaxMessageSize),
			)
			return grpc.NewServer(opts...)
		},
		Logger: logger,
	})
}
