// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/updates/updatecheck"
	"github.com/open-wander/wander/nomad/structs"
)

const (
	updateCheckProduct = "wander"

	// updateCheckIDFile holds the random ID of this agent, in the data
	// directory.
	updateCheckIDFile = "update-check-id"

	// updateCheckIDLen is the length of the agent and the cluster ID, in hex
	// characters.
	updateCheckIDLen = 32

	// updateCheckClusterPrefix separates this use of the cluster ID from any
	// other hash of it. Changing it makes every cluster count as a new one.
	updateCheckClusterPrefix = "wander-update-check-v1:"

	updateCheckDocs = "https://github.com/open-wander/wander/blob/main/docs/operations/update-check.md"
)

// updateCheckCluster is the part of the server that the update check reads.
type updateCheckCluster interface {
	IsLeader() bool
	// ClusterMetadata returns nil until the first leader has written it.
	ClusterMetadata() (*structs.ClusterMetadata, error)
}

// updateCheckRequest is everything an agent sends. The privacy notice and
// docs/operations/update-check.md list these fields.
type updateCheckRequest struct {
	Version    string `json:"version"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	Role       string `json:"role"`
	InstanceID string `json:"instance_id,omitempty"`
	ClusterID  string `json:"cluster_id,omitempty"`
}

// updateChecker asks the update service which release is the latest and which
// security advisories affect the running version, and logs the answer. It
// never downloads or changes anything.
type updateChecker struct {
	client  *updatecheck.Client
	logger  hclog.Logger
	version string
	role    string
	sendIDs bool
	dataDir string

	// cluster is nil on an agent that is not a server.
	cluster updateCheckCluster
}

// newUpdateChecker returns nil when the configuration or the environment turns
// the check off.
func newUpdateChecker(config *Config, cluster updateCheckCluster, logger hclog.Logger, lookupEnv func(string) (string, bool)) *updateChecker {
	if updateCheckDisabled(config, lookupEnv) {
		return nil
	}

	u := &updateChecker{
		logger:  logger.Named("update_check"),
		version: updatecheck.NormaliseVersion(config.Version.VersionNumber()),
		role:    "client",
		sendIDs: !config.DisableAnonymousSignature && !envIsSet(lookupEnv, "WANDER_DISABLE_USAGE_REPORTING"),
		dataDir: config.DataDir,
	}
	if config.Server.Enabled {
		u.role = "server"
		u.cluster = cluster
	}
	u.client = &updatecheck.Client{UserAgent: "Wander/" + u.version}
	return u
}

func updateCheckDisabled(config *Config, lookupEnv func(string) (string, bool)) bool {
	return config.DisableUpdateCheck == nil || *config.DisableUpdateCheck ||
		updatecheck.Disabled(updateCheckProduct, lookupEnv) ||
		envIsSet(lookupEnv, "CHECKPOINT_DISABLE")
}

func envIsSet(lookupEnv func(string) (string, bool), name string) bool {
	v, ok := lookupEnv(name)
	return ok && v != ""
}

// run checks shortly after startup and then about once a day until ctx is
// cancelled.
func (u *updateChecker) run(ctx context.Context, opts updatecheck.Options) {
	sent := "version, operating system, architecture and role"
	if u.sendIDs {
		sent += ", a random agent ID and, from the leader, an ID derived from the cluster ID"
	}
	u.logger.Info("checking for new releases about once a day",
		"url", updatecheck.DefaultBaseURL,
		"sends", sent,
		"turn_off", "disable_update_check = true",
		"leave_out_ids", "disable_anonymous_signature = true",
		"docs", updateCheckDocs)

	updatecheck.Run(ctx, u.check, opts)
}

func (u *updateChecker) check(ctx context.Context) error {
	err := u.checkOnce(ctx)
	if err != nil && ctx.Err() == nil {
		u.logger.Debug("update check failed", "error", err)
	}
	return err
}

func (u *updateChecker) checkOnce(ctx context.Context) error {
	body, err := json.Marshal(u.request())
	if err != nil {
		return err
	}
	file, err := u.client.CheckProduct(ctx, updateCheckProduct, body)
	if err != nil {
		return err
	}
	result, err := updatecheck.Evaluate(file, u.version, u.role)
	if err != nil {
		return err
	}

	if result.UpdateAvailable {
		msg, fields := updatecheck.AvailableMessage(result)
		u.logger.Info(msg, updateCheckLogArgs(updatecheck.EventAvailable, fields)...)
	}
	for _, notice := range result.Notices {
		msg, fields := updatecheck.SecurityMessage(result.Running, notice)
		u.logger.Warn(msg, updateCheckLogArgs(updatecheck.EventSecurity, fields)...)
	}
	return nil
}

func updateCheckLogArgs(event string, fields []updatecheck.Field) []any {
	return append([]any{"event", event}, updatecheck.KV(fields)...)
}

func (u *updateChecker) request() updateCheckRequest {
	req := updateCheckRequest{
		Version: u.version,
		OS:      allowedOrOther(runtime.GOOS, "linux", "darwin", "windows", "freebsd"),
		Arch:    allowedOrOther(runtime.GOARCH, "amd64", "arm64", "arm"),
		Role:    u.role,
	}
	if !u.sendIDs {
		return req
	}

	// Without a stable ID the check is sent without one, which the service
	// answers and does not count. A new ID each day would count one agent as
	// many.
	if u.dataDir != "" {
		id, err := updateCheckInstanceID(u.dataDir)
		if err != nil {
			u.logger.Debug("checking for updates without an agent ID", "error", err)
		}
		req.InstanceID = id
	}
	req.ClusterID = u.clusterID()
	return req
}

func allowedOrOther(value string, allowed ...string) string {
	for _, a := range allowed {
		if value == a {
			return value
		}
	}
	return "other"
}

// clusterID returns an ID for the cluster on the leader and nothing on any
// other agent. It is a hash, so that the ID in Raft never leaves the cluster.
func (u *updateChecker) clusterID() string {
	if u.cluster == nil || !u.cluster.IsLeader() {
		return ""
	}
	meta, err := u.cluster.ClusterMetadata()
	if err != nil || meta == nil || meta.ClusterID == "" {
		return ""
	}
	return deriveUpdateCheckClusterID(meta.ClusterID)
}

func deriveUpdateCheckClusterID(clusterID string) string {
	sum := sha256.Sum256([]byte(updateCheckClusterPrefix + clusterID))
	return hex.EncodeToString(sum[:])[:updateCheckIDLen]
}

// updateCheckInstanceID reads the random ID of this agent, and creates it when
// the file is missing or does not hold one.
func updateCheckInstanceID(dataDir string) (string, error) {
	path := filepath.Join(dataDir, updateCheckIDFile)

	id, err := readUpdateCheckID(path)
	if err == nil && validUpdateCheckID(id) {
		return id, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}

	raw := make([]byte, updateCheckIDLen/2)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("failed to generate an ID: %w", err)
	}
	id = hex.EncodeToString(raw)
	if err := writeUpdateCheckID(dataDir, path, id); err != nil {
		return "", err
	}
	return id, nil
}

func readUpdateCheckID(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- fixed file name in the agent's own data directory
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	// One byte more than an ID and a newline, so that a longer file is not
	// mistaken for a valid one.
	data, err := io.ReadAll(io.LimitReader(f, updateCheckIDLen+3))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func validUpdateCheckID(id string) bool {
	if len(id) != updateCheckIDLen || strings.ToLower(id) != id {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// writeUpdateCheckID replaces the file in one step, so that an agent stopped
// halfway does not leave part of an ID. os.CreateTemp gives it mode 0600.
func writeUpdateCheckID(dataDir, path, id string) error {
	tmp, err := os.CreateTemp(dataDir, updateCheckIDFile+".tmp-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	_, err = tmp.WriteString(id + "\n")
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// serverClusterMetadata reads what the update check needs from the agent's
// server.
type serverClusterMetadata struct{ agent *Agent }

func (s serverClusterMetadata) IsLeader() bool {
	server := s.agent.Server()
	return server != nil && server.IsLeader()
}

func (s serverClusterMetadata) ClusterMetadata() (*structs.ClusterMetadata, error) {
	server := s.agent.Server()
	if server == nil {
		return nil, nil
	}
	return server.State().ClusterMetadata(nil)
}

// startUpdateCheck starts the check in the background, unless it is turned
// off. The returned function stops it.
func (c *Command) startUpdateCheck(config *Config) func() {
	checker := newUpdateChecker(config, serverClusterMetadata{c.agent}, c.agent.logger, os.LookupEnv)
	if checker == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	go checker.run(ctx, updatecheck.Options{})
	return cancel
}
