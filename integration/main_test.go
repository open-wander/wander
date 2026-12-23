// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Integration Cluster Fixture
//
// Project: Wander
//
// TestMain owns the cluster every test runs against. It clears the operator's
// NOMAD_*, WANDER_*, CONSUL_*, VAULT_* and BAO_* variables, builds the node
// image from the checkout's linux binary for the host's architecture, starts
// compose.yml through Testcontainers, bootstraps ACLs on the servers and gives
// every client in servers the management token, sets up the Consul auth method
// tasks and services log in with, and removes the stack when the
// run ends. A failed run saves each container's log, and the Consul and dockerd
// logs from inside the nodes, under results/.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	consulapi "github.com/hashicorp/consul/api"
	vaultapi "github.com/hashicorp/vault/api"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/compose"

	"github.com/open-wander/wander/api"
)

// -------------------------------------------------------------------------
// CONSTANTS
// -------------------------------------------------------------------------

const (
	consulImage    = "hashicorp/consul:2.1.0@sha256:259fd02f2544fe1aa03fa49efd3b105c8dd67106d710a72f5e898110266356f7"
	vaultImage     = "hashicorp/vault:2.2.2@sha256:dfa48c2fa2b0099ccb47681ec5c4804bf5aec9d6879ecfee07ad4b92a5427ad6"
	openbaoImage   = "openbao/openbao:2.7.3@sha256:ba4b133eb9586630024e71a617e66f37f29cc3534cdd46a6233e098ceded8dc9"
	vaultRootToken = "root"
	nodeRepo       = "wander-it-node"
	nodeTag        = "local"
	nodeImage      = nodeRepo + ":" + nodeTag
	wanderBinary   = "../pkg/integration/wander"
	upTimeout      = 5 * time.Minute

	// consulRootToken is the Consul management token compose.yml configures.
	consulRootToken = "00000000-0000-4000-8000-000000000001"

	// consulClientToken is the Wander clients' token consul-init creates.
	consulClientToken = "00000000-0000-4000-8000-000000000002"
)

// clusterEnvPrefixes are the variable prefixes that can point a client at a
// real cluster.
var clusterEnvPrefixes = []string{"NOMAD_", "WANDER_", "CONSUL_", "VAULT_", "BAO_"}

// serverNames lists the Wander server services in compose.yml.
var serverNames = []string{"wander-server-1", "wander-server-2", "wander-server-3"}

// servers holds an API client for each Wander server, keyed by service name,
// each carrying the management token. TestMain fills it before any test runs.
var servers map[string]*api.Client

// serverAddrs holds the published http address of each Wander server, keyed by
// service name, for tests that build a client with another token.
var serverAddrs map[string]string

// cluster is the running stack, for tests that run a command in a node.
var cluster *compose.DockerCompose

// consulClient, vaultClient and openbaoClient reach the Consul servers, the dev
// Vault and the dev OpenBao, which tests read to see what Wander registered
// and what tokens it got. Each carries its backend's root or management token.
var (
	consulClient  *consulapi.Client
	vaultClient   *vaultapi.Client
	openbaoClient *vaultapi.Client
)

// -------------------------------------------------------------------------
// FIXTURE
// -------------------------------------------------------------------------

// TestMain starts the cluster, runs the tests and exits with their result.
func TestMain(m *testing.M) {
	os.Exit(run(m))
}

// run is the body of TestMain, kept separate so deferred teardown runs before
// os.Exit.
func run(m *testing.M) int {
	scrubClusterEnv()
	ctx := context.Background()

	if err := buildStackImages(ctx); err != nil {
		return fail(err)
	}

	stack, err := compose.NewDockerComposeWith(
		compose.WithStackFiles(stackFiles...),
		compose.StackIdentifier(stackName),
	)
	if err != nil {
		return fail(fmt.Errorf("load compose.yml: %w", err))
	}
	stack.WithEnv(map[string]string{
		"CONSUL_IMAGE":  consulImage,
		"VAULT_IMAGE":   vaultImage,
		"OPENBAO_IMAGE": openbaoImage,
		"NODE_IMAGE":    stackNodeImage,
	})

	cluster = stack
	defer func() {
		err := stack.Down(context.Background(), compose.RemoveOrphans(true), compose.RemoveVolumes(true))
		if err != nil {
			fmt.Fprintf(os.Stderr, "integration: stack down: %v\n", err)
		}
	}()

	upCtx, cancel := context.WithTimeout(ctx, upTimeout)
	defer cancel()
	if err := stack.Up(upCtx, compose.Wait(true)); err != nil {
		saveLogs(ctx, stack)
		return fail(fmt.Errorf("stack up: %w", err))
	}

	if err := connectClients(ctx, stack); err != nil {
		saveLogs(ctx, stack)
		return fail(err)
	}

	code := m.Run()
	if code != 0 {
		saveLogs(ctx, stack)
	}
	return code
}

// scrubClusterEnv unsets every variable with a cluster prefix before anything
// reads the environment, so no client can reach the operator's real cluster.
func scrubClusterEnv() {
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		for _, prefix := range clusterEnvPrefixes {
			if strings.HasPrefix(name, prefix) {
				os.Unsetenv(name)
			}
		}
	}
}

// fail reports a setup error and returns the exit code for it.
func fail(err error) int {
	fmt.Fprintf(os.Stderr, "integration: %v\n", err)
	return 1
}

// -------------------------------------------------------------------------
// NODE IMAGE
// -------------------------------------------------------------------------

// buildNodeImage builds node/Dockerfile around the checkout's wander binary
// and tags it nodeImage, which compose.yml runs with pull_policy never.
func buildNodeImage(ctx context.Context) error {
	if _, err := os.Stat(wanderBinary); err != nil {
		return fmt.Errorf("no wander binary at %s, build it with `make integration-cluster-test`: %w", wanderBinary, err)
	}

	dir, err := os.MkdirTemp("", "wander-it-node-")
	if err != nil {
		return fmt.Errorf("build context: %w", err)
	}
	defer os.RemoveAll(dir)

	files := map[string]string{
		"node/Dockerfile":     "Dockerfile",
		"node/entrypoint.sh":  "entrypoint.sh",
		"node/agentctl":       "agentctl",
		"node/secrets-plugin": "secrets-plugin",
		wanderBinary:          "wander",
	}
	for src, dst := range files {
		if err := copyExecutable(src, filepath.Join(dir, dst)); err != nil {
			return fmt.Errorf("build context: %w", err)
		}
	}

	provider, err := testcontainers.NewDockerProvider()
	if err != nil {
		return fmt.Errorf("docker provider: %w", err)
	}
	defer provider.Close()

	consul := consulImage
	_, err = provider.BuildImage(ctx, &testcontainers.ContainerRequest{
		Context:   dir,
		Repo:      nodeRepo,
		Tag:       nodeTag,
		BuildArgs: map[string]*string{"CONSUL_IMAGE": &consul},
		KeepImage: true,
	})
	if err != nil {
		return fmt.Errorf("build %s: %w", nodeImage, err)
	}
	return nil
}

// copyExecutable copies src to dst with mode 0755, which the Dockerfile's COPY
// keeps in the image.
func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// -------------------------------------------------------------------------
// API CLIENTS
// -------------------------------------------------------------------------

// connectClients fills servers, consulClient, vaultClient and openbaoClient,
// each built from the host port Docker published for the service, and lets the
// stack set up Consul before any job can need it.
func connectClients(ctx context.Context, stack *compose.DockerCompose) error {
	servers = make(map[string]*api.Client, len(serverNames))
	serverAddrs = make(map[string]string, len(serverNames))
	for _, name := range serverNames {
		addr, err := publishedAddr(ctx, stack, name, "4646/tcp")
		if err != nil {
			return err
		}
		serverAddrs[name] = addr
		if servers[name], err = newClient(addr, ""); err != nil {
			return fmt.Errorf("client for %s: %w", name, err)
		}
	}
	if err := bootstrapACL(ctx); err != nil {
		return err
	}

	addr, err := publishedAddr(ctx, stack, "consul-server-1", "8500/tcp")
	if err != nil {
		return err
	}
	if consulClient, err = consulapi.NewClient(&consulapi.Config{Address: addr, Token: consulRootToken}); err != nil {
		return fmt.Errorf("consul client: %w", err)
	}
	if err := setupStackConsul(consulClient); err != nil {
		return err
	}

	if vaultClient, err = rootSecretsClient(ctx, stack, "vault"); err != nil {
		return err
	}
	if openbaoClient, err = rootSecretsClient(ctx, stack, "openbao"); err != nil {
		return err
	}
	return nil
}

// rootSecretsClient returns a Vault API client with the dev root token for the
// compose service svc, Vault or OpenBao, which both publish 8200.
func rootSecretsClient(ctx context.Context, stack *compose.DockerCompose, svc string) (*vaultapi.Client, error) {
	addr, err := publishedAddr(ctx, stack, svc, "8200/tcp")
	if err != nil {
		return nil, err
	}
	c, err := vaultapi.NewClient(&vaultapi.Config{Address: addr})
	if err != nil {
		return nil, fmt.Errorf("%s client: %w", svc, err)
	}
	c.SetToken(vaultRootToken)
	return c, nil
}

// publishedAddr returns the http://host:port address Docker published for
// port on svc's container.
func publishedAddr(ctx context.Context, stack *compose.DockerCompose, svc, port string) (string, error) {
	ctr, err := stack.ServiceContainer(ctx, svc)
	if err != nil {
		return "", fmt.Errorf("find %s: %w", svc, err)
	}
	addr, err := ctr.PortEndpoint(ctx, port, "http")
	if err != nil {
		return "", fmt.Errorf("published port %s for %s: %w", port, svc, err)
	}
	return addr, nil
}

// newClient returns an API client for addr that sends token, if any; run
// scrubClusterEnv first.
func newClient(addr, token string) (*api.Client, error) {
	return api.NewClient(&api.Config{Address: addr, SecretID: token})
}

// aclBootstrapTimeout bounds how long the servers may take to accept the ACL
// bootstrap after the leader is elected.
const aclBootstrapTimeout = time.Minute

// aclBootstrapDone starts the error a server returns to a bootstrap once ACLs
// have been bootstrapped, from nomad/acl_endpoint.go.
const aclBootstrapDone = "ACL bootstrap already done"

// bootstrapACL bootstraps ACLs once, through the first server, and gives every
// client in servers the management token it returns. The tests that do not
// care about ACLs run as management, so they need no change. The bootstrap is
// sent until a server accepts it, because it can answer "not ready" for a
// moment after the leader is elected. The error it returns once a bootstrap has
// run stops the loop at once: the token of that bootstrap cannot be read back,
// so sending it again until the deadline cannot succeed.
func bootstrapACL(ctx context.Context) error {
	deadline := time.Now().Add(aclBootstrapTimeout)
	for {
		token, _, err := servers[serverNames[0]].ACLTokens().Bootstrap(nil)
		if err == nil {
			for _, c := range servers {
				c.SetSecretID(token.SecretID)
			}
			return nil
		}
		if strings.Contains(err.Error(), aclBootstrapDone) || time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("bootstrap ACLs: %w", err)
		}
		time.Sleep(pollGap)
	}
}

// -------------------------------------------------------------------------
// FAILURE LOGS
// -------------------------------------------------------------------------

// saveLogs writes each service's container log, and the log files the node
// entrypoint keeps inside the container, to results/<UTC time>/.
func saveLogs(ctx context.Context, stack *compose.DockerCompose) {
	dir := filepath.Join("results", time.Now().UTC().Format("20060102T150405Z"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "integration: results dir: %v\n", err)
		return
	}
	for _, svc := range stack.Services() {
		ctr, err := stack.ServiceContainer(ctx, svc)
		if err != nil {
			fmt.Fprintf(os.Stderr, "integration: find %s: %v\n", svc, err)
			continue
		}
		if err := saveContainerLog(ctx, ctr, filepath.Join(dir, svc+".log")); err != nil {
			fmt.Fprintf(os.Stderr, "integration: log for %s: %v\n", svc, err)
		}
		for _, path := range entrypointLogs(svc) {
			dst := filepath.Join(dir, svc+"."+filepath.Base(path))
			if err := saveContainerFile(ctx, ctr, path, dst); err != nil {
				fmt.Fprintf(os.Stderr, "integration: %s from %s: %v\n", path, svc, err)
			}
		}
	}
	fmt.Fprintf(os.Stderr, "integration: container logs saved to %s\n", dir)
}

// entrypointLogs returns the files the node entrypoint logs to inside svc's
// container: the Consul agent on every Wander node, and dockerd on clients.
func entrypointLogs(svc string) []string {
	switch {
	case strings.HasPrefix(svc, "wander-server-"):
		return []string{"/var/log/consul.log"}
	case strings.HasPrefix(svc, "wander-client-"):
		return []string{"/var/log/consul.log", "/var/log/dockerd.log"}
	}
	return nil
}

// saveContainerLog writes the container's stdout and stderr to dst.
func saveContainerLog(ctx context.Context, ctr testcontainers.Container, dst string) error {
	logs, err := ctr.Logs(ctx)
	if err != nil {
		return err
	}
	return writeFile(dst, logs)
}

// saveContainerFile copies the file at path inside the container to dst.
func saveContainerFile(ctx context.Context, ctr testcontainers.Container, path, dst string) error {
	file, err := ctr.CopyFileFromContainer(ctx, path)
	if err != nil {
		return err
	}
	return writeFile(dst, file)
}

// writeFile copies r to a new file at dst and closes r.
func writeFile(dst string, r io.ReadCloser) error {
	defer r.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
