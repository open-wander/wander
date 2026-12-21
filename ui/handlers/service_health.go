package handlers

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/components"
	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
	"github.com/open-wander/wander/ui/templates/partials/servicespartials"
)

const (
	// Each check read is forwarded to the allocation's client node, so a
	// page reads a bounded number at a time and gives up on slow nodes.
	serviceHealthMaxAllocations = 50
	serviceHealthConcurrency    = 8
	serviceHealthReadTimeout    = 10 * time.Second
)

type allocationScope struct{ namespace, allocID string }

// registrationRows attaches check health to each registration. A failed read
// changes only the rows of that allocation, never the whole page.
func (h *Handler) registrationRows(r *http.Request, registrations []*api.ServiceRegistration) []servicespartials.RegistrationRow {
	requestNamespace := GetNamespaceFromRequest(r)
	scopeOf := func(registration *api.ServiceRegistration) allocationScope {
		namespace := registration.Namespace
		if namespace == "" {
			namespace = requestNamespace
		}
		return allocationScope{namespace: namespace, allocID: registration.AllocID}
	}

	var scopes []allocationScope
	index := make(map[allocationScope]int)
	for _, registration := range registrations {
		if registration == nil || registration.AllocID == "" {
			continue
		}
		scope := scopeOf(registration)
		if _, seen := index[scope]; !seen {
			index[scope] = len(scopes)
			scopes = append(scopes, scope)
		}
	}

	type allocationResult struct {
		state    string
		services []allocationspartials.AllocationServiceChecks
		skipped  bool
	}
	results := make([]allocationResult, len(scopes))
	client := h.NomadClientForRequest(r)
	var wg sync.WaitGroup
	slots := make(chan struct{}, serviceHealthConcurrency)
	for i, scope := range scopes {
		switch {
		case i >= serviceHealthMaxAllocations:
			results[i].skipped = true
		case client == nil:
			results[i].state = allocationspartials.CheckStateUnavailable
		default:
			wg.Add(1)
			slots <- struct{}{}
			go func(i int, scope allocationScope) {
				defer wg.Done()
				defer func() { <-slots }()
				ctx, cancel := context.WithTimeout(r.Context(), serviceHealthReadTimeout)
				defer cancel()
				query := serviceQueryOptions(r, scope.namespace).WithContext(ctx)
				results[i].state, results[i].services = h.fetchAllocationChecks(client, scope.allocID, query)
			}(i, scope)
		}
	}
	wg.Wait()

	region := GetRegionFromRequest(r)
	rows := make([]servicespartials.RegistrationRow, 0, len(registrations))
	for _, registration := range registrations {
		if registration == nil {
			continue
		}
		row := servicespartials.RegistrationRow{
			Registration: registration,
			Health:       servicespartials.ServiceHealth{State: servicespartials.HealthUnknown},
			Namespace:    scopeOf(registration).namespace,
			Region:       region,
		}
		if position, ok := index[scopeOf(registration)]; ok && registration.AllocID != "" {
			result := results[position]
			switch {
			case result.skipped:
			case result.state == allocationspartials.CheckStateReady:
				row.Health = instanceHealth(result.services, registration.ServiceName)
			case result.state == allocationspartials.CheckStateDenied:
				row.Health.State = servicespartials.HealthDenied
			default:
				row.Health.State = servicespartials.HealthUnavailable
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// instanceHealth rolls up the checks of every task-level service with the
// registration's name; a registration does not say which task it came from.
func instanceHealth(groups []allocationspartials.AllocationServiceChecks, serviceName string) servicespartials.ServiceHealth {
	health := servicespartials.ServiceHealth{State: servicespartials.HealthNone}
	for _, group := range groups {
		if group.Service != serviceName {
			continue
		}
		for _, check := range group.Checks {
			health.Total++
			state := check.Status
			switch state {
			case servicespartials.HealthSuccess:
				health.Healthy++
			case servicespartials.HealthFailure:
			default:
				state = servicespartials.HealthPending
			}
			if health.State == servicespartials.HealthNone {
				health.State = state
			} else {
				health.State = servicespartials.WorstHealthState(health.State, state)
			}
		}
	}
	return health
}

// Health serves the per-service aggregate that the services list loads for
// each row. Every failure is rendered as a 200 summary in its unreadable
// state: htmx does not swap other statuses, so an error page would leave the
// row on its placeholder for ever, and one service's failure must change only
// its own cell.
func (h *ServicesHandler) Health(w http.ResponseWriter, r *http.Request, serviceName string) {
	namespace := GetNamespaceFromRequest(r)
	if !IsHTMXRequest(r) {
		if h.canReadServices(w, r, namespace) {
			http.Redirect(w, r, components.ScopedURL("/ui/services/"+url.PathEscape(serviceName), namespace, GetRegionFromRequest(r)), http.StatusSeeOther)
		}
		return
	}
	if !servicesReadable(r, namespace) {
		h.renderHealthSummary(w, r, servicespartials.ServiceHealth{State: servicespartials.HealthDenied})
		return
	}
	client := h.handler.NomadClientForRequest(r)
	if client == nil {
		h.renderHealthSummary(w, r, servicespartials.ServiceHealth{State: servicespartials.HealthUnavailable})
		return
	}
	registrations, _, err := client.Services().Get(serviceName, serviceQueryOptions(r, namespace))
	if err != nil {
		state := servicespartials.HealthUnavailable
		if apiResponseHasStatus(err, http.StatusForbidden) {
			state = servicespartials.HealthDenied
		}
		h.handler.logger.Warn("failed to fetch service registrations for health", "service", serviceName, "error", err)
		h.renderHealthSummary(w, r, servicespartials.ServiceHealth{State: state})
		return
	}
	scoped := registrations[:0:0]
	for _, registration := range registrations {
		if registration != nil && (namespace == "*" || registration.Namespace == "" || registration.Namespace == namespace) {
			scoped = append(scoped, registration)
		}
	}
	rows := h.handler.registrationRows(r, scoped)
	instances := make([]servicespartials.ServiceHealth, len(rows))
	for i, row := range rows {
		instances[i] = row.Health
	}
	h.renderHealthSummary(w, r, servicespartials.AggregateHealth(instances))
}

func (h *ServicesHandler) renderHealthSummary(w http.ResponseWriter, r *http.Request, health servicespartials.ServiceHealth) {
	if err := servicespartials.ServiceHealthSummary(health).Render(r.Context(), w); err != nil {
		h.handler.logger.Error("failed to render service health", "error", err)
	}
}
