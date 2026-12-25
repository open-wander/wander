// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package template

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	ctconf "github.com/hashicorp/consul-template/config"
	"github.com/hashicorp/consul-template/manager"
	"github.com/hashicorp/consul-template/signals"
	envparse "github.com/hashicorp/go-envparse"
	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/wander/client/allocrunner/taskrunner/changemode"
	"github.com/open-wander/wander/client/allocrunner/taskrunner/interfaces"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/client/taskenv"
	"github.com/open-wander/wander/nomad/structs"
)

const (
	// consulTemplateSourceName is the source name when using the TaskHooks.
	consulTemplateSourceName = "Template"

	// missingDepEventLimit is the number of missing dependencies that will be
	// logged before we switch to showing just the number of missing
	// dependencies.
	missingDepEventLimit = 3

	// DefaultMaxTemplateEventRate is the default maximum rate at which a
	// template event should be fired.
	DefaultMaxTemplateEventRate = 3 * time.Second
)

var (
	sourceEscapesErr = errors.New("template source path escapes alloc directory")
	destEscapesErr   = errors.New("template destination path escapes alloc directory")
)

// TaskTemplateManager is used to run a set of templates for a given task
type TaskTemplateManager struct {
	// config holds the template managers configuration
	config *TaskTemplateManagerConfig

	// lookup allows looking up the set of Nomad templates by their consul-template ID
	lookup map[string][]*structs.Template

	// runner is the consul-template runner for the templates that are
	// rendered again when their data changes
	runner *manager.Runner

	// onceRunner and onceLookup are the runner and lookup for the once
	// templates. consul-template's once mode applies to a whole runner, so
	// those templates need a runner of their own.
	onceRunner *manager.Runner
	onceLookup map[string][]*structs.Template

	// handle is used to execute scripts
	handle     interfaces.ScriptExecutor
	handleLock sync.Mutex

	// firstRenderOnce keeps the scripts flagged to run on the first render
	// from running more than once for this manager.
	firstRenderOnce sync.Once

	// signals is a lookup map from the string representation of a signal to its
	// actual signal
	signals map[string]os.Signal

	// shutdownCh is used to signal and started goroutine to shutdown
	shutdownCh chan struct{}

	// shutdown marks whether the manager has been shutdown
	shutdown     bool
	shutdownLock sync.Mutex
}

// TaskTemplateManagerConfig is used to configure an instance of the
// TaskTemplateManager
type TaskTemplateManagerConfig struct {
	// UnblockCh is closed when the template has been rendered
	UnblockCh chan struct{}

	// Lifecycle is used to interact with the task the template manager is being
	// run for
	Lifecycle interfaces.TaskLifecycle

	// Events is used to emit events for the task
	Events interfaces.EventEmitter

	// Templates is the set of templates we are managing
	Templates []*structs.Template

	// ClientConfig is the Nomad Client configuration
	ClientConfig *config.Config

	// ConsulNamespace is the Consul namespace for the task
	ConsulNamespace string

	// ConsulToken is the task's own Consul token, empty when it has none.
	ConsulToken string

	// VaultToken is the Vault token for the task.
	VaultToken string

	// VaultNamespace is the Vault namespace for the task
	VaultNamespace string

	// TaskDir is the task's directory
	TaskDir string

	// EnvBuilder is the environment variable builder for the task.
	EnvBuilder *taskenv.Builder

	// MaxTemplateEventRate is the maximum rate at which we should emit events.
	MaxTemplateEventRate time.Duration

	// NomadNamespace is the Nomad namespace for the task
	NomadNamespace string

	// NomadToken is the Nomad token or identity claim for the task
	NomadToken string
}

// Validate validates the configuration.
func (c *TaskTemplateManagerConfig) Validate() error {
	if c == nil {
		return fmt.Errorf("Nil config passed")
	} else if c.UnblockCh == nil {
		return fmt.Errorf("Invalid unblock channel given")
	} else if c.Lifecycle == nil {
		return fmt.Errorf("Invalid lifecycle hooks given")
	} else if c.Events == nil {
		return fmt.Errorf("Invalid event hook given")
	} else if c.ClientConfig == nil {
		return fmt.Errorf("Invalid client config given")
	} else if c.TaskDir == "" {
		return fmt.Errorf("Invalid task directory given: %q", c.TaskDir)
	} else if c.EnvBuilder == nil {
		return fmt.Errorf("Invalid task environment given")
	} else if c.MaxTemplateEventRate == 0 {
		return fmt.Errorf("Invalid max template event rate given")
	}

	return nil
}

func NewTaskTemplateManager(config *TaskTemplateManagerConfig) (*TaskTemplateManager, error) {
	// Check pre-conditions
	if err := config.Validate(); err != nil {
		return nil, err
	}

	tm := &TaskTemplateManager{
		config:     config,
		shutdownCh: make(chan struct{}),
	}

	// Parse the signals that we need
	for _, tmpl := range config.Templates {
		if tmpl.ChangeSignal == "" {
			continue
		}

		sig, err := signals.Parse(tmpl.ChangeSignal)
		if err != nil {
			return nil, fmt.Errorf("Failed to parse signal %q", tmpl.ChangeSignal)
		}

		if tm.signals == nil {
			tm.signals = make(map[string]os.Signal)
		}

		tm.signals[tmpl.ChangeSignal] = sig
	}

	// Build a consul-template runner for each kind of template
	var watched, once []*structs.Template
	for _, tmpl := range config.Templates {
		if tmpl.Once {
			once = append(once, tmpl)
		} else {
			watched = append(watched, tmpl)
		}
	}
	watchedConfig, onceConfig := *config, *config
	watchedConfig.Templates, onceConfig.Templates = watched, once

	runner, lookup, err := templateRunner(&watchedConfig, false)
	if err != nil {
		return nil, err
	}
	tm.runner = runner
	tm.lookup = lookup

	tm.onceRunner, tm.onceLookup, err = templateRunner(&onceConfig, true)
	if err != nil {
		tm.Stop()
		return nil, err
	}

	go tm.run()
	return tm, nil
}

// Stop is used to stop the consul-template runner
func (tm *TaskTemplateManager) Stop() {
	tm.shutdownLock.Lock()
	defer tm.shutdownLock.Unlock()

	if tm.shutdown {
		return
	}

	close(tm.shutdownCh)
	tm.shutdown = true

	// Stop the consul-template runners
	if tm.runner != nil {
		tm.runner.Stop()
	}
	if tm.onceRunner != nil {
		tm.onceRunner.Stop()
	}
}

// SetDriverHandle sets the executor. The first handle given after the task was
// unblocked also runs the scripts flagged to run on the first render.
func (tm *TaskTemplateManager) SetDriverHandle(executor interfaces.ScriptExecutor) {
	tm.handleLock.Lock()
	defer tm.handleLock.Unlock()
	tm.handle = executor

	// The template hook also gives a new manager the previous handle before
	// it has rendered. Waiting for the unblock leaves those scripts to the
	// handle given when the task starts.
	select {
	case <-tm.config.UnblockCh:
		tm.firstRenderOnce.Do(func() {
			go tm.handleChangeModeScript(tm.firstRenderScripts())
		})
	default:
	}
}

// firstRenderScripts returns the change scripts flagged to run on the first
// render. Once templates are left out, as they are in the reference.
func (tm *TaskTemplateManager) firstRenderScripts() []*structs.ChangeScript {
	var scripts []*structs.ChangeScript
	for _, tmpl := range tm.config.Templates {
		if !tmpl.Once && tmpl.ChangeMode == structs.TemplateChangeModeScript &&
			tmpl.ChangeScript != nil && tmpl.ChangeScript.RunOnFirstRender {
			scripts = append(scripts, tmpl.ChangeScript)
		}
	}
	return scripts
}

// run is the long lived loop that handles errors and templates being rendered
func (tm *TaskTemplateManager) run() {
	// Both runners are nil if there are no templates
	if tm.runner == nil && tm.onceRunner == nil {
		// Unblock the start if there is nothing to do
		close(tm.config.UnblockCh)
		return
	}

	// Start the runners
	if tm.runner != nil {
		go tm.runner.Start()
	}
	if tm.onceRunner != nil {
		go tm.onceRunner.Start()
	}

	// Block till all the templates have been rendered. The runners are
	// awaited in turn: one that renders while the other is awaited is not
	// missed, as consul-template buffers its render signals.
	if tm.runner != nil {
		tm.handleFirstRender(tm.runner, tm.lookup)
	}
	if tm.onceRunner != nil {
		tm.handleFirstRender(tm.onceRunner, tm.onceLookup)
	}

	// Detect if there was a shutdown.
	select {
	case <-tm.shutdownCh:
		return
	default:
	}

	// Read environment variables from env templates before we unblock
	envMap, err := loadTemplateEnv(tm.config.Templates, tm.config.EnvBuilder.Build())
	if err != nil {
		changemode.KillFailed(context.Background(), tm.config.Lifecycle,
			fmt.Sprintf("Template failed to read environment variables: %v", err))
		return
	}
	tm.config.EnvBuilder.SetTemplateEnv(envMap)

	// Unblock the task
	close(tm.config.UnblockCh)

	// Only the watched templates render again, so without them, or if all
	// templates are change mode no-op, we can exit here
	if tm.runner == nil || tm.allTemplatesNoop() {
		return
	}

	// handle all subsequent render events.
	tm.handleTemplateRerenders(time.Now())
}

// handleFirstRender blocks till all of the runner's templates have been
// rendered
func (tm *TaskTemplateManager) handleFirstRender(runner *manager.Runner, lookup map[string][]*structs.Template) {
	// missingDependencies is the set of missing dependencies.
	var missingDependencies map[string]struct{}

	// eventTimer is used to trigger the firing of an event showing the missing
	// dependencies.
	eventTimer := time.NewTimer(tm.config.MaxTemplateEventRate)
	if !eventTimer.Stop() {
		<-eventTimer.C
	}

	// outstandingEvent tracks whether there is an outstanding event that should
	// be fired.
	outstandingEvent := false

	// Wait till all the templates have been rendered
WAIT:
	for {
		select {
		case <-tm.shutdownCh:
			return
		case err, ok := <-runner.ErrCh:
			if !ok {
				continue
			}

			changemode.KillFailed(context.Background(), tm.config.Lifecycle,
				fmt.Sprintf("Template failed: %v", err))
		case <-runner.TemplateRenderedCh():
			// A template has been rendered, figure out what to do
			events := runner.RenderEvents()

			// Not all templates have been rendered yet
			if len(events) < len(lookup) {
				continue
			}

			dirty := false
			for _, event := range events {
				// This template hasn't been rendered
				if event.LastWouldRender.IsZero() {
					continue WAIT
				}
				if event.WouldRender && event.DidRender {
					dirty = true
				}
			}

			// if there's a driver handle then the task is already running and
			// that changes how we want to behave on first render
			if dirty && tm.config.Lifecycle.IsRunning() {
				handledRenders := make(map[string]time.Time, len(lookup))
				tm.onTemplateRendered(runner, lookup, handledRenders, time.Time{})
			}

			break WAIT
		case <-runner.RenderEventCh():
			events := runner.RenderEvents()
			joinedSet := make(map[string]struct{})
			for _, event := range events {
				missing := event.MissingDeps
				if missing == nil {
					continue
				}

				for _, dep := range missing.List() {
					joinedSet[dep.String()] = struct{}{}
				}
			}

			// Check to see if the new joined set is the same as the old
			different := len(joinedSet) != len(missingDependencies)
			if !different {
				for k := range joinedSet {
					if _, ok := missingDependencies[k]; !ok {
						different = true
						break
					}
				}
			}

			// Nothing to do
			if !different {
				continue
			}

			// Update the missing set
			missingDependencies = joinedSet

			// Update the event timer channel
			if !outstandingEvent {
				// We got new data so reset
				outstandingEvent = true
				eventTimer.Reset(tm.config.MaxTemplateEventRate)
			}
		case <-eventTimer.C:
			if missingDependencies == nil {
				continue
			}

			// Clear the outstanding event
			outstandingEvent = false
			tm.config.Events.EmitEvent(MissingEvent(slices.Collect(maps.Keys(missingDependencies))))
		}
	}
}

// MissingEvent is the task event that names the dependencies a render is
// waiting for, sorted and cut to missingDepEventLimit names. The secrets hook
// emits the same event while a secret is missing.
func MissingEvent(missing []string) *structs.TaskEvent {
	missing = slices.Sorted(slices.Values(missing))
	if l := len(missing); l > missingDepEventLimit {
		missing = append(missing[:missingDepEventLimit], fmt.Sprintf("and %d more", l-missingDepEventLimit))
	}
	return structs.NewTaskEvent(consulTemplateSourceName).
		SetDisplayMessage("Missing: " + strings.Join(missing, ", "))
}

// handleTemplateRerenders is used to handle template render events after they
// have all rendered. It takes action based on which set of templates re-render.
// The passed allRenderedTime is the time at which all templates have rendered.
// This is used to avoid signaling the task for any render event before hand.
func (tm *TaskTemplateManager) handleTemplateRerenders(allRenderedTime time.Time) {
	// A lookup for the last time the template was handled
	handledRenders := make(map[string]time.Time, len(tm.config.Templates))

	for {
		select {
		case <-tm.shutdownCh:
			return
		case err, ok := <-tm.runner.ErrCh:
			if !ok {
				continue
			}

			changemode.KillFailed(context.Background(), tm.config.Lifecycle,
				fmt.Sprintf("Template failed: %v", err))
		case <-tm.runner.TemplateRenderedCh():
			tm.onTemplateRendered(tm.runner, tm.lookup, handledRenders, allRenderedTime)
		}
	}
}

func (tm *TaskTemplateManager) onTemplateRendered(runner *manager.Runner, lookup map[string][]*structs.Template,
	handledRenders map[string]time.Time, allRenderedTime time.Time) {

	var handling []string
	signals := make(map[string]struct{})
	scripts := []*structs.ChangeScript{}
	restart := false
	var splay time.Duration

	events := runner.RenderEvents()
	for id, event := range events {

		// First time through
		if allRenderedTime.After(event.LastDidRender) || allRenderedTime.Equal(event.LastDidRender) {
			handledRenders[id] = allRenderedTime
			continue
		}

		// We have already handled this one
		if htime := handledRenders[id]; htime.After(event.LastDidRender) || htime.Equal(event.LastDidRender) {
			continue
		}

		// Lookup the template and determine what to do
		tmpls, ok := lookup[id]
		if !ok {
			changemode.KillFailed(context.Background(), tm.config.Lifecycle,
				fmt.Sprintf("Template runner returned unknown template id %q", id))
			return
		}

		// Read environment variables from templates
		envMap, err := loadTemplateEnv(tm.config.Templates, tm.config.EnvBuilder.Build())
		if err != nil {
			changemode.KillFailed(context.Background(), tm.config.Lifecycle,
				fmt.Sprintf("Template failed to read environment variables: %v", err))
			return
		}
		tm.config.EnvBuilder.SetTemplateEnv(envMap)

		for _, tmpl := range tmpls {
			switch tmpl.ChangeMode {
			case structs.TemplateChangeModeSignal:
				signals[tmpl.ChangeSignal] = struct{}{}
			case structs.TemplateChangeModeRestart:
				restart = true
			case structs.TemplateChangeModeScript:
				scripts = append(scripts, tmpl.ChangeScript)
			case structs.TemplateChangeModeNoop:
				continue
			}

			if tmpl.Splay > splay {
				splay = tmpl.Splay
			}
		}

		handling = append(handling, id)
	}

	shouldHandle := restart || len(signals) != 0 || len(scripts) != 0
	if !shouldHandle {
		return
	}

	// Apply splay timeout to avoid applying change_mode too frequently.
	if splay != 0 {
		ns := splay.Nanoseconds()
		offset := rand.Int63n(ns) // #nosec G404 -- splay only spreads template restarts in time and is not security relevant
		t := time.Duration(offset)

		select {
		case <-time.After(t):
		case <-tm.shutdownCh:
			return
		}
	}

	// Update handle time
	for _, id := range handling {
		handledRenders[id] = events[id].LastDidRender
	}

	if restart {
		_ = changemode.Apply(context.Background(), tm.config.Lifecycle, hclog.NewNullLogger(),
			changemode.Change{Source: "Template", Message: "Template with change_mode restart re-rendered", Restart: true})
	} else {
		// Handle signals and scripts since the task may have multiple
		// templates with mixed change_mode values.
		tm.handleChangeModeSignal(signals)
		tm.handleChangeModeScript(scripts)
	}
}

// handleChangeModeSignal sends each re-rendered template's change signal to the
// task, and kills the task as failed when a signal cannot be sent.
func (tm *TaskTemplateManager) handleChangeModeSignal(signals map[string]struct{}) {
	_ = changemode.Apply(context.Background(), tm.config.Lifecycle, hclog.NewNullLogger(),
		changemode.Change{Source: "Template", Message: "Template re-rendered", Signals: slices.Sorted(maps.Keys(signals))})
}

func (tm *TaskTemplateManager) handleChangeModeScript(scripts []*structs.ChangeScript) {
	// process script execution concurrently
	var wg sync.WaitGroup
	for _, script := range scripts {
		wg.Add(1)
		go tm.processScript(script, &wg)
	}
	wg.Wait()
}

// handleScriptError is a helper function that produces a TaskKilling event and
// emits a message
func (tm *TaskTemplateManager) handleScriptError(script *structs.ChangeScript, msg string) {
	ev := structs.NewTaskEvent(structs.TaskHookFailed).SetDisplayMessage(msg)
	tm.config.Events.EmitEvent(ev)

	if script.FailOnError {
		changemode.KillFailed(context.Background(), tm.config.Lifecycle,
			"Template script failed, task is being killed")
	}
}

// processScript is used for executing change_mode script and handling errors
func (tm *TaskTemplateManager) processScript(script *structs.ChangeScript, wg *sync.WaitGroup) {
	defer wg.Done()

	// SetDriverHandle can replace the handle while a script runs
	tm.handleLock.Lock()
	handle := tm.handle
	tm.handleLock.Unlock()

	if handle == nil {
		failureMsg := fmt.Sprintf(
			"Template failed to run script %v with arguments %v because task driver doesn't support the exec operation",
			script.Command,
			script.Args,
		)
		tm.handleScriptError(script, failureMsg)
		return
	}
	_, exitCode, err := handle.Exec(script.Timeout, script.Command, script.Args)
	if err != nil {
		failureMsg := fmt.Sprintf(
			"Template failed to run script %v with arguments %v on change: %v Exit code: %v",
			script.Command,
			script.Args,
			err,
			exitCode,
		)
		tm.handleScriptError(script, failureMsg)
		return
	}
	if exitCode != 0 {
		failureMsg := fmt.Sprintf(
			"Template ran script %v with arguments %v on change but it exited with code code: %v",
			script.Command,
			script.Args,
			exitCode,
		)
		tm.handleScriptError(script, failureMsg)
		return
	}
	tm.config.Events.EmitEvent(structs.NewTaskEvent(structs.TaskHookMessage).
		SetDisplayMessage(
			fmt.Sprintf(
				"Template successfully ran script %v with arguments: %v. Exit code: %v",
				script.Command,
				script.Args,
				exitCode,
			)))
}

// allTemplatesNoop returns whether all the managed templates have change mode noop.
func (tm *TaskTemplateManager) allTemplatesNoop() bool {
	for _, tmpl := range tm.config.Templates {
		if tmpl.ChangeMode != structs.TemplateChangeModeNoop {
			return false
		}
	}

	return true
}

// templateRunner returns a consul-template runner for the given templates and a
// lookup by destination to the template. If no templates are in the config, a
// nil template runner and lookup is returned. A once runner stops watching
// after it has rendered every template.
func templateRunner(config *TaskTemplateManagerConfig, once bool) (
	*manager.Runner, map[string][]*structs.Template, error) {

	if len(config.Templates) == 0 {
		return nil, nil, nil
	}

	// Parse the templates
	ctmplMapping, err := parseTemplateConfigs(config)
	if err != nil {
		return nil, nil, err
	}

	// Create the runner configuration.
	runnerConfig, err := newRunnerConfig(config, ctmplMapping)
	if err != nil {
		return nil, nil, err
	}
	runnerConfig.Once = once

	runner, err := manager.NewRunner(runnerConfig, false)
	if err != nil {
		return nil, nil, err
	}

	// Set Nomad's environment variables.
	// consul-template falls back to the host process environment if a
	// variable isn't explicitly set in the configuration, so we need
	// to mask the environment out to ensure only the task env vars are
	// available.
	runner.Env = maskProcessEnv(config.EnvBuilder.Build().All())

	// Build the lookup
	idMap := runner.TemplateConfigMapping()
	lookup := make(map[string][]*structs.Template, len(idMap))
	for id, ctmpls := range idMap {
		for _, ctmpl := range ctmpls {
			templates := lookup[id]
			templates = append(templates, ctmplMapping[ctmpl])
			lookup[id] = templates
		}
	}

	return runner, lookup, nil
}

// maskProcessEnv masks away any environment variable not found in task env.
// It manipulates the parameter directly and returns it without copying.
func maskProcessEnv(env map[string]string) map[string]string {
	procEnvs := os.Environ()
	for _, e := range procEnvs {
		ekv := strings.SplitN(e, "=", 2)
		if _, ok := env[ekv[0]]; !ok {
			env[ekv[0]] = ""
		}
	}

	return env
}

// parseTemplateConfigs converts the tasks templates in the config into
// consul-templates
func parseTemplateConfigs(config *TaskTemplateManagerConfig) (map[*ctconf.TemplateConfig]*structs.Template, error) {
	sandboxEnabled := !config.ClientConfig.TemplateConfig.DisableSandbox
	taskEnv := config.EnvBuilder.Build()

	ctmpls := make(map[*ctconf.TemplateConfig]*structs.Template, len(config.Templates))
	for _, tmpl := range config.Templates {
		var src, dest string
		if tmpl.SourcePath != "" {
			var escapes bool
			src, escapes = taskEnv.ClientPath(tmpl.SourcePath, false)
			if escapes && sandboxEnabled {
				return nil, sourceEscapesErr
			}
		}

		if tmpl.DestPath != "" {
			var escapes bool
			dest, escapes = taskEnv.ClientPath(tmpl.DestPath, true)
			if escapes && sandboxEnabled {
				return nil, destEscapesErr
			}
		}

		ct := ctconf.DefaultTemplateConfig()
		ct.Source = &src
		ct.Destination = &dest
		ct.Contents = &tmpl.EmbeddedTmpl
		ct.LeftDelim = &tmpl.LeftDelim
		ct.RightDelim = &tmpl.RightDelim
		ct.ErrMissingKey = &tmpl.ErrMissingKey
		ct.FunctionDenylist = config.ClientConfig.TemplateConfig.FunctionDenylist
		if sandboxEnabled {
			ct.SandboxPath = &config.TaskDir
		}

		if tmpl.Wait != nil {
			if err := tmpl.Wait.Validate(); err != nil {
				return nil, err
			}

			ct.Wait = &ctconf.WaitConfig{
				Enabled: new(true),
				Min:     tmpl.Wait.Min,
				Max:     tmpl.Wait.Max,
			}
		}

		// Set the permissions
		if tmpl.Perms != "" {
			v, err := strconv.ParseUint(tmpl.Perms, 8, 12)
			if err != nil {
				return nil, fmt.Errorf("Failed to parse %q as octal: %v", tmpl.Perms, err)
			}
			m := os.FileMode(v)
			ct.Perms = &m
		}
		// Set ownership
		if tmpl.Uid != nil && *tmpl.Uid >= 0 {
			ct.Uid = tmpl.Uid
		}
		if tmpl.Gid != nil && *tmpl.Gid >= 0 {
			ct.Gid = tmpl.Gid
		}

		ct.Finalize()

		ctmpls[ct] = tmpl
	}

	return ctmpls, nil
}

// templateConsulToken returns the token a task's templates read Consul with:
// the task's own, else the client agent's when the client allows it. Otherwise
// it is a token Consul refuses, as the reference sends, so that neither the
// client's token nor the Consul agent's default token is used.
func templateConsulToken(taskToken string, cc *config.Config) string {
	switch {
	case taskToken != "":
		return taskToken
	case cc.TemplateConfig != nil && cc.TemplateConfig.UseClientConsulToken:
		return cc.ConsulConfig.Token
	default:
		return "invalid-token"
	}
}

// newRunnerConfig returns a consul-template runner configuration, setting the
// Vault and Consul configurations based on the clients configs.
func newRunnerConfig(config *TaskTemplateManagerConfig,
	templateMapping map[*ctconf.TemplateConfig]*structs.Template) (*ctconf.Config, error) {

	cc := config.ClientConfig
	conf := ctconf.DefaultConfig()

	// Gather the consul-template templates
	flat := ctconf.TemplateConfigs(make([]*ctconf.TemplateConfig, 0, len(templateMapping)))
	for ctmpl := range templateMapping {
		local := ctmpl
		flat = append(flat, local)
	}
	conf.Templates = &flat

	// Set the amount of time to do a blocking query for.
	if cc.TemplateConfig.BlockQueryWaitTime != nil {
		conf.BlockQueryWaitTime = cc.TemplateConfig.BlockQueryWaitTime
	}

	// Set the stale-read threshold to allow queries to be served by followers
	// if the last replicated data is within this bound.
	if cc.TemplateConfig.MaxStale != nil {
		conf.MaxStale = cc.TemplateConfig.MaxStale
	}

	// Set the minimum and maximum amount of time to wait for the cluster to reach
	// a consistent state before rendering a template.
	if cc.TemplateConfig.Wait != nil {
		// If somehow the WaitConfig wasn't set correctly upstream, return an error.
		var err error
		err = cc.TemplateConfig.Wait.Validate()
		if err != nil {
			return nil, err
		}
		conf.Wait, err = cc.TemplateConfig.Wait.ToConsulTemplate()
		if err != nil {
			return nil, err
		}
	}

	// Make sure any template specific configuration set by the job author is within
	// the bounds set by the operator.
	if cc.TemplateConfig.WaitBounds != nil {
		// If somehow the WaitBounds weren't set correctly upstream, return an error.
		err := cc.TemplateConfig.WaitBounds.Validate()
		if err != nil {
			return nil, err
		}

		// Check and override with bounds
		for _, tmpl := range *conf.Templates {
			if tmpl.Wait == nil || !*tmpl.Wait.Enabled {
				continue
			}
			if cc.TemplateConfig.WaitBounds.Min != nil {
				if tmpl.Wait.Min != nil && *tmpl.Wait.Min < *cc.TemplateConfig.WaitBounds.Min {
					tmpl.Wait.Min = &*cc.TemplateConfig.WaitBounds.Min
				}
			}
			if cc.TemplateConfig.WaitBounds.Max != nil {
				if tmpl.Wait.Max != nil && *tmpl.Wait.Max > *cc.TemplateConfig.WaitBounds.Max {
					tmpl.Wait.Max = &*cc.TemplateConfig.WaitBounds.Max
				}
			}
		}
	}

	// Set up the Consul config
	if cc.ConsulConfig != nil {
		conf.Consul.Address = &cc.ConsulConfig.Addr
		conf.Consul.Token = new(templateConsulToken(config.ConsulToken, cc))

		// Get the Consul namespace from agent config. This is the lower level
		// of precedence (beyond default).
		if cc.ConsulConfig.Namespace != "" {
			conf.Consul.Namespace = &cc.ConsulConfig.Namespace
		}

		if cc.ConsulConfig.EnableSSL != nil && *cc.ConsulConfig.EnableSSL {
			verify := cc.ConsulConfig.VerifySSL != nil && *cc.ConsulConfig.VerifySSL
			conf.Consul.SSL = &ctconf.SSLConfig{
				Enabled: new(true),
				Verify:  &verify,
				Cert:    &cc.ConsulConfig.CertFile,
				Key:     &cc.ConsulConfig.KeyFile,
				CaCert:  &cc.ConsulConfig.CAFile,
			}
		}

		if cc.ConsulConfig.Auth != "" {
			parts := strings.SplitN(cc.ConsulConfig.Auth, ":", 2)
			if len(parts) != 2 {
				return nil, fmt.Errorf("Failed to parse Consul Auth config")
			}

			conf.Consul.Auth = &ctconf.AuthConfig{
				Enabled:  new(true),
				Username: &parts[0],
				Password: &parts[1],
			}
		}

		// Set the user-specified Consul RetryConfig
		if cc.TemplateConfig.ConsulRetry != nil {
			var err error
			err = cc.TemplateConfig.ConsulRetry.Validate()
			if err != nil {
				return nil, err
			}
			conf.Consul.Retry, err = cc.TemplateConfig.ConsulRetry.ToConsulTemplate()
			if err != nil {
				return nil, err
			}
		}
	}

	// Get the Consul namespace from job/group config. This is the higher level
	// of precedence if set (above agent config).
	if config.ConsulNamespace != "" {
		conf.Consul.Namespace = &config.ConsulNamespace
	}

	if err := SetVaultConfig(conf, cc, config.VaultToken, config.VaultNamespace); err != nil {
		return nil, err
	}
	if err := SetNomadConfig(conf, cc, config.NomadToken, config.NomadNamespace); err != nil {
		return nil, err
	}

	conf.Finalize()
	return conf, nil
}

// SetVaultConfig points a consul-template configuration at the client's Vault
// cluster with a task's Vault token and namespace. The template runner and the
// secrets hook share it, so both reach Vault with the same TLS and retry
// settings.
func SetVaultConfig(conf *ctconf.Config, cc *config.Config, token, namespace string) error {
	// Set even without Vault, so nothing is picked up from the environment.
	emptyStr := ""
	conf.Vault.RenewToken = new(false)
	conf.Vault.Token = &emptyStr
	if cc.VaultConfig == nil || !cc.VaultConfig.IsEnabled() {
		return nil
	}

	conf.Vault.Address = &cc.VaultConfig.Addr
	conf.Vault.Token = &token

	// The task's namespace takes precedence over the agent's.
	if cc.VaultConfig.Namespace != "" {
		conf.Vault.Namespace = &cc.VaultConfig.Namespace
	}
	if namespace != "" {
		conf.Vault.Namespace = &namespace
	}

	if strings.HasPrefix(cc.VaultConfig.Addr, "https") || cc.VaultConfig.TLSCertFile != "" {
		skipVerify := cc.VaultConfig.TLSSkipVerify != nil && *cc.VaultConfig.TLSSkipVerify
		verify := !skipVerify
		conf.Vault.SSL = &ctconf.SSLConfig{
			Enabled:    new(true),
			Verify:     &verify,
			Cert:       &cc.VaultConfig.TLSCertFile,
			Key:        &cc.VaultConfig.TLSKeyFile,
			CaCert:     &cc.VaultConfig.TLSCaFile,
			CaPath:     &cc.VaultConfig.TLSCaPath,
			ServerName: &cc.VaultConfig.TLSServerName,
		}
	} else {
		conf.Vault.SSL = &ctconf.SSLConfig{
			Enabled:    new(false),
			Verify:     new(false),
			Cert:       &emptyStr,
			Key:        &emptyStr,
			CaCert:     &emptyStr,
			CaPath:     &emptyStr,
			ServerName: &emptyStr,
		}
	}

	if cc.TemplateConfig.VaultRetry == nil {
		return nil
	}
	if err := cc.TemplateConfig.VaultRetry.Validate(); err != nil {
		return err
	}
	retry, err := cc.TemplateConfig.VaultRetry.ToConsulTemplate()
	if err != nil {
		return err
	}
	conf.Vault.Retry = retry
	return nil
}

// SetNomadConfig points a consul-template configuration at the agent's own
// API, through the in-memory dialer, with a task's Nomad token and namespace.
// The template runner and the secrets hook share it.
func SetNomadConfig(conf *ctconf.Config, cc *config.Config, token, namespace string) error {
	conf.Nomad.Namespace = &namespace
	conf.Nomad.Transport.CustomDialer = cc.TemplateDialer
	conf.Nomad.Token = &token
	if cc.TemplateConfig == nil || cc.TemplateConfig.NomadRetry == nil {
		return nil
	}
	if err := cc.TemplateConfig.NomadRetry.Validate(); err != nil {
		return err
	}
	retry, err := cc.TemplateConfig.NomadRetry.ToConsulTemplate()
	if err != nil {
		return err
	}
	conf.Nomad.Retry = retry
	return nil
}

// loadTemplateEnv loads task environment variables from all templates.
func loadTemplateEnv(tmpls []*structs.Template, taskEnv *taskenv.TaskEnv) (map[string]string, error) {
	all := make(map[string]string, 50)
	for _, t := range tmpls {
		if !t.Envvars {
			continue
		}

		// we checked escape before we rendered the file
		dest, _ := taskEnv.ClientPath(t.DestPath, true)
		f, err := os.Open(dest) // #nosec G304 -- dest is resolved with taskEnv.ClientPath, and the escape check ran before the template was rendered
		if err != nil {
			return nil, fmt.Errorf("error opening env template: %v", err)
		}
		defer f.Close()

		// Parse environment fil
		vars, err := envparse.Parse(f)
		if err != nil {
			return nil, fmt.Errorf("error parsing env template %q: %v", dest, err)
		}
		maps.Copy(all, vars)
	}
	return all, nil
}
