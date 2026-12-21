// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Task Secrets
//
// Project: Wander
//
// Fetches a task's secrets from Nomad Variables and Vault. It uses the same
// consul-template lookups as templates, so a missing secret produces the same
// task event, and KV v2 paths and retries work the same way. The values are
// never written to disk by this package, though the task's environment, which
// can hold them, is kept in the client's state like any other.
// -------------------------------------------------------------------------------

package secrets

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	ctconf "github.com/hashicorp/consul-template/config"
	dep "github.com/hashicorp/consul-template/dependency"
	"github.com/hashicorp/consul-template/manager"
	"github.com/hashicorp/consul-template/watch"
	"github.com/open-wander/wander/client/allocrunner/taskrunner/interfaces"
	"github.com/open-wander/wander/client/allocrunner/taskrunner/template"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/nomad/structs"
)

// engineKVv2 is the vault engine setting for a KV version 2 mount, whose
// values are under the data key of the response.
const engineKVv2 = "kv_v2"

// Config is what fetching a task's secrets needs. NomadNamespace is the job's
// namespace, used when a secret sets none. EventRate is the shortest time
// between two events naming the missing secrets; zero means the template
// default.
type Config struct {
	ClientConfig   *config.Config
	Events         interfaces.EventEmitter
	VaultToken     string
	VaultNamespace string
	NomadToken     string
	NomadNamespace string
	EventRate      time.Duration
}

// Fetch fetches all the secrets at the same time and returns their values by
// secret name and key, and the Vault lease of each read that came with one.
// While any secret is missing it waits, and emits the same Missing event as a
// template. It returns early only when ctx ends or an operator's retry limit
// is reached, and then still returns the leases it took, which the caller
// must revoke.
func Fetch(ctx context.Context, cfg *Config, secrets []*structs.Secret) (map[string]map[string]string, []Lease, error) {
	// Secrets with the same lookup are fetched once
	waiting := make(map[string][]*structs.Secret)
	queries := make([]dep.Dependency, 0, len(secrets))
	for _, s := range secrets {
		q, err := query(s, cfg.NomadNamespace)
		if err != nil {
			return nil, nil, fmt.Errorf("secret %q: %w", s.Name, err)
		}
		if _, ok := waiting[q.String()]; !ok {
			queries = append(queries, q)
		}
		waiting[q.String()] = append(waiting[q.String()], s)
	}

	conf := ctconf.DefaultConfig()
	if err := template.SetVaultConfig(conf, cfg.ClientConfig, cfg.VaultToken, cfg.VaultNamespace); err != nil {
		return nil, nil, err
	}
	if err := template.SetNomadConfig(conf, cfg.ClientConfig, cfg.NomadToken, cfg.NomadNamespace); err != nil {
		return nil, nil, err
	}
	conf.Finalize()
	clients, err := manager.NewClientSet(conf)
	if err != nil {
		return nil, nil, err
	}
	defer clients.Stop()

	w := watch.NewWatcher(&watch.NewWatcherInput{
		Clients:        clients,
		Once:           true,
		RetryFuncVault: watch.RetryFunc(conf.Vault.Retry.RetryFunc()),
		RetryFuncNomad: watch.RetryFunc(conf.Nomad.Retry.RetryFunc()),
	})
	defer w.Stop()
	for _, q := range queries {
		if _, err := w.Add(q); err != nil {
			return nil, nil, err
		}
	}

	rate := cfg.EventRate
	if rate == 0 {
		rate = template.DefaultMaxTemplateEventRate
	}
	timer := time.NewTimer(rate)
	defer timer.Stop()
	outstanding := true

	values := make(map[string]map[string]string, len(secrets))
	var leases []Lease
	for len(waiting) > 0 {
		select {
		case <-ctx.Done():
			return nil, leases, ctx.Err()
		case err := <-w.ErrCh():
			return nil, leases, err
		case v := <-w.DataCh():
			key := v.Dependency().String()
			var names []string
			for _, s := range waiting[key] {
				values[s.Name] = secretValues(s, v.Data())
				names = append(names, s.Name)
			}
			if d, ok := v.Data().(*dep.Secret); ok && d.LeaseID != "" {
				leases = append(leases, Lease{
					ID:        d.LeaseID,
					Duration:  time.Duration(d.LeaseDuration) * time.Second,
					Renewable: d.Renewable,
					Secrets:   names,
				})
			}
			delete(waiting, key)

			// Name the secrets still missing in a new event, as templates do
			if !outstanding && len(waiting) > 0 {
				timer.Reset(rate)
				outstanding = true
			}
		case <-timer.C:
			outstanding = false
			cfg.Events.EmitEvent(template.MissingEvent(slices.Collect(maps.Keys(waiting))))
		}
	}
	return values, leases, nil
}

// query returns the consul-template lookup for a secret. A Nomad lookup
// waits until the variable exists; a Vault lookup is retried until it does.
func query(s *structs.Secret, jobNamespace string) (dep.Dependency, error) {
	switch s.Provider {
	case structs.SecretProviderNomad:
		namespace := jobNamespace
		if ns, ok := s.Config["namespace"].(string); ok && ns != "" {
			namespace = ns
		}
		q, err := dep.NewNVGetQuery(namespace, s.Path)
		if err != nil {
			return nil, err
		}
		q.EnableBlocking()
		return q, nil
	case structs.SecretProviderVault:
		return dep.NewVaultReadQuery(s.Path)
	default:
		return nil, fmt.Errorf("provider %q is not built in", s.Provider)
	}
}

// secretValues returns a secret's keys and values from a lookup's result.
// With the wrong vault engine the keys are not the secret's own, so
// references to them stay literal, as in Nomad 2.1.1.
func secretValues(s *structs.Secret, data any) map[string]string {
	out := make(map[string]string)
	switch d := data.(type) {
	case *dep.NomadVarItems:
		for k, item := range *d {
			out[k] = item.Value
		}
	case *dep.Secret:
		fields := d.Data
		if engine, _ := s.Config["engine"].(string); engine == engineKVv2 {
			fields, _ = d.Data["data"].(map[string]any)
		}
		for k, v := range fields {
			out[k] = formatValue(v)
		}
	}
	return out
}

// formatValue writes a value as Nomad 2.1.1 does: Go's default formatting,
// with a null written as <no value>.
func formatValue(v any) string {
	if v == nil {
		return "<no value>"
	}
	return fmt.Sprint(v)
}
