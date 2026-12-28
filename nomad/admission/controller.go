// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	hclog "github.com/hashicorp/go-hclog"
	plugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	"github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
	"github.com/open-wander/wander/nomad/structs/config"
)

// ErrNotRunning is returned by a call to a controller whose plugin is not up.
// It is what the controller's failure policy is applied to.
var ErrNotRunning = errors.New("the controller is not running")

// serverProtocolVersions are the versions of wander.admission.v1 this server
// speaks, offered to a controller for negotiation.
var serverProtocolVersions = []uint32{admission.ProtocolVersion1}

// exitPollInterval is how often the supervisor looks at whether a plugin
// process is still there. go-plugin offers no notification, and a poll this
// slow costs nothing next to admission itself.
const exitPollInterval = 500 * time.Millisecond

// drainTimeout bounds how long a plugin that is being replaced is given to
// finish the calls already in it. A call cannot outlive the controller's own
// timeout, so this only has to be a little longer than that.
const drainTimeout = 30 * time.Second

// restart backoff bounds for a plugin that keeps dying.
const (
	restartBackoffMin = 1 * time.Second
	restartBackoffMax = 2 * time.Minute
)

// Controller is one configured admission controller and the plugin process
// behind it. It is safe for concurrent use: the pipeline calls it from every
// job submission at once, while the supervisor replaces the process underneath.
type Controller struct {
	name       string
	logger     hclog.Logger
	runtimeDir string

	// pluginDir can change under a running controller, because a reload may
	// move it without changing anything that needs a restart.
	pluginDir atomic.Pointer[string]

	// cfg is swapped when a reload changes only what can be applied without a
	// restart, so a call in flight keeps the settings it started with.
	cfg atomic.Pointer[config.AdmissionControllerConfig]

	mu      sync.Mutex
	running *instance
	downErr error

	// ctx lives as long as the controller does. Cancelling it is how the
	// supervisor is told to give up, and it bounds the calls the controller
	// makes on its own account rather than on a submission's.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// instance is one plugin process and the client talking to it.
type instance struct {
	client   *plugin.Client
	service  proto.AdmissionServiceClient
	binary   *stagedBinary
	protocol uint32

	// what the controller said about itself at start
	reportedName    string
	reportedVersion string
	roles           []string
	operations      []string
	objectKinds     []string

	// inflight counts the calls inside this process, so a replaced plugin is
	// not killed under a submission that is already waiting on it.
	inflight sync.WaitGroup
}

func newController(parent context.Context, cfg *config.AdmissionControllerConfig, pluginDir, runtimeDir string, logger hclog.Logger) *Controller {
	c := &Controller{
		name:       cfg.Name,
		logger:     logger.Named(cfg.Name),
		runtimeDir: runtimeDir,
	}
	c.ctx, c.cancel = context.WithCancel(parent)
	c.cfg.Store(cfg)
	c.setPluginDir(pluginDir)
	return c
}

func (c *Controller) setPluginDir(dir string) { c.pluginDir.Store(&dir) }

func (c *Controller) currentPluginDir() string {
	if dir := c.pluginDir.Load(); dir != nil {
		return *dir
	}
	return ""
}

// Name is the controller's configured name, which is how it is referred to in
// logs, warnings, audit records and metrics.
func (c *Controller) Name() string { return c.name }

// Config is the configuration in force now. A reload may replace it between
// two calls, which is deliberate: that is how a timeout or a failure policy
// takes effect without a restart.
func (c *Controller) Config() *config.AdmissionControllerConfig {
	return c.cfg.Load()
}

// FailurePolicy is what to do when a call to this controller fails.
func (c *Controller) FailurePolicy() string {
	return c.Config().FailurePolicy
}

// SkipsNamespace reports whether this controller is configured to stay out of
// a namespace.
func (c *Controller) SkipsNamespace(namespace string) bool {
	return c.Config().SkipsNamespace(namespace)
}

// Wants reports whether the controller asked to be called for an operation on
// an object kind, in the role the caller needs. A controller that is down has
// still been described, so a submission that it would not have been called for
// is not held up by its failure policy.
func (c *Controller) Wants(role, operation, kind string) bool {
	c.mu.Lock()
	inst := c.running
	c.mu.Unlock()
	if inst == nil {
		// Nothing is known about a controller that has never started. Treating
		// it as interested is the conservative reading: under the default
		// policy the submission fails rather than slipping past a controller
		// that might have rejected it.
		return true
	}
	return admission.HasRole(inst.roles, role) &&
		admission.WantsOperation(inst.operations, operation) &&
		admission.WantsObjectKind(inst.objectKinds, kind)
}

// Describe reports what the controller said about itself at start, and nil
// when it is not running.
func (c *Controller) Describe() *proto.DescribeResponse {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil {
		return nil
	}
	return &proto.DescribeResponse{
		Name:             c.running.reportedName,
		Version:          c.running.reportedVersion,
		ProtocolVersions: []uint32{c.running.protocol},
		Roles:            slices.Clone(c.running.roles),
		Operations:       slices.Clone(c.running.operations),
		ObjectKinds:      slices.Clone(c.running.objectKinds),
	}
}

// Running reports whether the plugin is up, and why it is not when it is down.
func (c *Controller) Running() (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running != nil {
		return true, nil
	}
	if c.downErr != nil {
		return false, c.downErr
	}
	return false, ErrNotRunning
}

// Mutate asks the controller for a patch. The returned error is the
// controller's to answer for and is subject to its failure policy.
func (c *Controller) Mutate(ctx context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
	inst, release, err := c.acquire()
	if err != nil {
		return nil, err
	}
	defer release()

	cfg := c.Config()
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	return inst.service.Mutate(ctx, req, callOptions(cfg)...)
}

// Validate asks the controller to accept or reject the job.
func (c *Controller) Validate(ctx context.Context, req *proto.ValidateRequest) (*proto.ValidateResponse, error) {
	inst, release, err := c.acquire()
	if err != nil {
		return nil, err
	}
	defer release()

	cfg := c.Config()
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	return inst.service.Validate(ctx, req, callOptions(cfg)...)
}

// callOptions bounds one call by the controller's configured message size.
// They are per call rather than per connection so that a reload changing
// max_message_size takes effect without restarting the plugin.
func callOptions(cfg *config.AdmissionControllerConfig) []grpc.CallOption {
	size := int(cfg.MaxMessageSize)
	return []grpc.CallOption{
		grpc.MaxCallRecvMsgSize(size),
		grpc.MaxCallSendMsgSize(size),
	}
}

// acquire takes a reference to the running plugin, so that it is not killed
// while the call is in it. The returned function releases the reference.
func (c *Controller) acquire() (*instance, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.running == nil {
		if c.downErr != nil {
			return nil, nil, fmt.Errorf("%w: %w", ErrNotRunning, c.downErr)
		}
		return nil, nil, ErrNotRunning
	}
	inst := c.running
	inst.inflight.Add(1)
	return inst, inst.inflight.Done, nil
}

// start launches the plugin and runs Describe on it. It is called once before
// the supervisor starts, so that a configuration problem fails agent startup
// rather than turning into a restart loop.
func (c *Controller) start() error {
	inst, err := c.launch(c.Config())
	if err != nil {
		c.setDown(err)
		return err
	}
	c.adopt(inst)
	return nil
}

// supervise keeps the plugin running. It returns when the controller is
// stopped.
func (c *Controller) supervise() {
	defer c.wg.Done()

	backoff := restartBackoffMin
	for {
		// Wait for the process to go away, or for the controller to be stopped.
		exited, stopped := c.waitForExit()
		if stopped {
			return
		}

		c.mu.Lock()
		if c.running != exited {
			// A reload replaced the plugin while this one was on its way out,
			// and has already taken care of it.
			c.mu.Unlock()
			continue
		}
		c.running = nil
		c.downErr = errors.New("the plugin exited")
		c.mu.Unlock()

		c.logger.Error("admission controller plugin exited; calls follow its failure policy",
			"failure_policy", c.Config().FailurePolicy)
		stopInstance(exited, 0)

		for {
			select {
			case <-c.ctx.Done():
				return
			case <-time.After(backoff):
			}

			// The binary is read and hashed again here: an operator who
			// replaced it without changing the configuration must not have the
			// new one started behind their back.
			inst, err := c.launch(c.Config())
			if err == nil {
				if !c.adopt(inst) {
					// A reload got there first. One of the two has to go, and
					// the reload's is the one the operator asked for.
					stopInstance(inst, 0)
				} else {
					c.logger.Info("admission controller plugin restarted",
						"sha256", inst.binary.SHA256)
				}
				backoff = restartBackoffMin
				break
			}

			c.setDown(err)
			c.logger.Error("cannot start the admission controller plugin; calls follow its failure policy",
				"error", err, "failure_policy", c.Config().FailurePolicy, "retry_in", backoff)
			backoff = min(backoff*2, restartBackoffMax)
		}
	}
}

// adopt makes inst the running plugin, unless something else already is, which
// is how the supervisor and a reload avoid leaving two processes behind.
func (c *Controller) adopt(inst *instance) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running != nil {
		return false
	}
	c.running, c.downErr = inst, nil
	return true
}

// waitForExit blocks until the plugin process is gone, returning the instance
// that went. The second return value reports that the controller was stopped
// instead, in which case there is nothing to restart.
func (c *Controller) waitForExit() (*instance, bool) {
	ticker := time.NewTicker(exitPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return nil, true
		case <-ticker.C:
		}

		c.mu.Lock()
		inst := c.running
		c.mu.Unlock()
		if inst != nil && inst.client.Exited() {
			return inst, false
		}
	}
}

func (c *Controller) setDown(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running = nil
	c.downErr = err
}

// launch stages the binary, starts the process and describes the controller.
func (c *Controller) launch(cfg *config.AdmissionControllerConfig) (*instance, error) {
	staged, err := stageBinary(c.currentPluginDir(), cfg.Plugin, cfg.SHA256, c.runtimeDir, c.name)
	if err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			removeStagedBinary(staged)
		}
	}()

	cmd := exec.Command(staged.Path) // #nosec G204 -- the server's own verified copy of a configured plugin
	cmd.Env = pluginEnvironment(cfg)
	switch {
	case cfg.User != "":
		if err := setPluginUser(cmd, cfg.User); err != nil {
			return nil, err
		}
	case agentIsRoot():
		return nil, errors.New("the server runs as root and the controller has no user set; " +
			"a controller never runs as root")
	}

	client := plugin.NewClient(&plugin.ClientConfig{
		HandshakeConfig: admission.Handshake,
		Plugins:         admission.PluginMap(nil),
		Cmd:             cmd,
		Logger:          newLimitedLogger(c.logger),
		StartTimeout:    cfg.StartupTimeout,
		AllowedProtocols: []plugin.Protocol{
			plugin.ProtocolGRPC,
		},
		// The plugin gets the handshake and the configured environment and
		// nothing else: the server's own environment can hold a Vault token,
		// cloud credentials and the operator's Wander token, none of which a
		// third-party controller has any business seeing.
		SkipHostEnv: true,
		// The plugin listens on a loopback port. Without this, any local user
		// could talk to it and have a job admitted or rejected on their say-so.
		AutoMTLS: true,
	})
	defer func() {
		if !started {
			client.Kill()
		}
	}()

	rpc, err := client.Client()
	if err != nil {
		return nil, describeStartFailure(err, c.runtimeDir)
	}
	raw, err := rpc.Dispense(admission.PluginName)
	if err != nil {
		return nil, err
	}
	service, ok := raw.(proto.AdmissionServiceClient)
	if !ok {
		return nil, fmt.Errorf("the plugin served %T, not an admission controller", raw)
	}

	inst := &instance{client: client, service: service, binary: staged}
	if err := c.describe(inst, cfg); err != nil {
		return nil, err
	}

	started = true
	c.logger.Info("started admission controller plugin",
		"plugin", staged.Source, "sha256", staged.SHA256,
		"controller_version", inst.reportedVersion, "protocol_version", inst.protocol,
		"roles", inst.roles, "operations", inst.operations)
	return inst, nil
}

// describe runs the handshake above go-plugin's: what the controller is, which
// versions of the protocol it speaks and what it wants to be called for.
func (c *Controller) describe(inst *instance, cfg *config.AdmissionControllerConfig) error {
	ctx, cancel := context.WithTimeout(c.ctx, cfg.StartupTimeout)
	defer cancel()

	resp, err := inst.service.Describe(ctx, &proto.DescribeRequest{
		ServerProtocolVersions: serverProtocolVersions,
	}, callOptions(cfg)...)
	if err != nil {
		return fmt.Errorf("the controller did not answer Describe: %w", err)
	}

	version, ok := admission.NegotiateProtocolVersion(serverProtocolVersions, resp.GetProtocolVersions())
	if !ok {
		return fmt.Errorf("the controller speaks protocol versions %v; this server speaks %v",
			resp.GetProtocolVersions(), serverProtocolVersions)
	}

	roles := make([]string, 0, len(resp.GetRoles()))
	for _, role := range resp.GetRoles() {
		if !slices.Contains(admission.Roles, role) {
			c.logger.Warn("ignoring a role this server does not know", "role", sanitizeLog(role))
			continue
		}
		roles = append(roles, role)
	}
	if len(roles) == 0 {
		return fmt.Errorf("the controller reported roles %v, none of which this server knows; "+
			"it would never be called", resp.GetRoles())
	}

	operations := make([]string, 0, len(resp.GetOperations()))
	for _, op := range resp.GetOperations() {
		if !slices.Contains(admission.Operations, op) {
			c.logger.Warn("ignoring an operation this server does not know", "operation", sanitizeLog(op))
			continue
		}
		operations = append(operations, op)
	}
	if len(resp.GetOperations()) > 0 && len(operations) == 0 {
		return fmt.Errorf("the controller reported operations %v, none of which this server knows; "+
			"it would never be called", resp.GetOperations())
	}

	kinds := make([]string, 0, len(resp.GetObjectKinds()))
	for _, kind := range resp.GetObjectKinds() {
		if kind != admission.ObjectKindJob {
			c.logger.Warn("ignoring an object kind this server does not know", "object_kind", sanitizeLog(kind))
			continue
		}
		kinds = append(kinds, kind)
	}
	if len(resp.GetObjectKinds()) > 0 && len(kinds) == 0 {
		return fmt.Errorf("the controller reported object kinds %v, none of which this server knows; "+
			"it would never be called", resp.GetObjectKinds())
	}

	inst.protocol = version
	inst.reportedName = sanitizeLog(resp.GetName())
	inst.reportedVersion = sanitizeLog(resp.GetVersion())
	inst.roles = roles
	inst.operations = operations
	inst.objectKinds = kinds
	return nil
}

// stop takes the plugin down, letting the calls already in it finish first.
func (c *Controller) stop() {
	c.cancel()
	c.wg.Wait()

	c.mu.Lock()
	inst := c.running
	c.running = nil
	c.downErr = errors.New("the controller was stopped")
	c.mu.Unlock()

	stopInstance(inst, drainTimeout)
}

// stopInstance kills a plugin process once the calls in it have finished or
// drain has elapsed, and removes the copy of the binary it ran.
func stopInstance(inst *instance, drain time.Duration) {
	if inst == nil {
		return
	}
	if drain > 0 {
		done := make(chan struct{})
		go func() {
			inst.inflight.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(drain):
		}
	}
	inst.client.Kill()
	removeStagedBinary(inst.binary)
}

// pluginEnvironment is everything the plugin process gets, in a stable order.
// go-plugin adds the handshake variables on top.
func pluginEnvironment(cfg *config.AdmissionControllerConfig) []string {
	env := make([]string, 0, len(cfg.Env))
	for k, v := range cfg.Env {
		env = append(env, k+"="+v)
	}
	sort.Strings(env)
	return env
}

// describeStartFailure turns a failure to launch into something an operator
// can act on. A permission error from the exec itself has two causes worth
// naming outright rather than leaving as "permission denied": the filesystem
// holding the data directory is mounted noexec, or a controller running as
// another user cannot walk down to the copy, because a directory on the way
// to it is reachable by its owner alone.
func describeStartFailure(err error, runtimeDir string) error {
	var errno syscall.Errno
	noexec := errors.Is(err, fs.ErrPermission) ||
		(errors.As(err, &errno) && (errno == syscall.ENOEXEC || errno == syscall.EACCES || errno == syscall.EPERM))
	if noexec {
		return fmt.Errorf("the plugin could not be executed from %s, which is where the server "+
			"keeps its verified copies; the filesystem holding the data directory may be mounted "+
			"noexec, or the user this controller runs as may not be able to traverse the data "+
			"directory: %w", runtimeDir, err)
	}
	return err
}

// replaceInstance puts a new plugin process in place of the running one and
// stops the old one in the background, so that a submission already waiting on
// it is answered rather than failed.
func (c *Controller) replaceInstance(inst *instance) {
	c.mu.Lock()
	old := c.running
	c.running, c.downErr = inst, nil
	c.mu.Unlock()

	c.logger.Info("replaced the admission controller plugin", "sha256", inst.binary.SHA256)
	go stopInstance(old, drainTimeout)
}

// pid is the process id of the running plugin, and zero when it is down. It is
// how a test tells a restart from a setting applied in place.
func (c *Controller) pid() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil {
		return 0
	}
	cfg := c.running.client.ReattachConfig()
	if cfg == nil {
		return 0
	}
	return cfg.Pid
}

// MaxMessageSize bounds one message to or from this controller, as configured.
func (c *Controller) MaxMessageSize() int64 {
	return int64(c.Config().MaxMessageSize)
}
