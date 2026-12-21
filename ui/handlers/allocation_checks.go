package handlers

import (
	"cmp"
	"net/http"
	"slices"
	"time"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
)

// declaredServiceChecks reports whether any Nomad-provider service in the
// allocation's task group declares a check, and names the Consul-provider
// services that do. The client only reports results for Nomad-provider
// checks; Consul-provider health lives in Consul.
func declaredServiceChecks(alloc *api.Allocation) (nomadChecks bool, consulServices []string) {
	if alloc == nil || alloc.Job == nil {
		return false, nil
	}
	var group *api.TaskGroup
	for _, candidate := range alloc.Job.TaskGroups {
		if candidate != nil && candidate.Name != nil && *candidate.Name == alloc.TaskGroup {
			group = candidate
			break
		}
	}
	if group == nil {
		return false, nil
	}
	services := slices.Clone(group.Services)
	for _, task := range group.Tasks {
		if task != nil {
			services = append(services, task.Services...)
		}
	}
	for _, service := range services {
		if service == nil || len(service.Checks) == 0 {
			continue
		}
		// An unset provider means Consul, the job specification default.
		if service.Provider == "nomad" {
			nomadChecks = true
		} else if !slices.Contains(consulServices, service.Name) {
			consulServices = append(consulServices, service.Name)
		}
	}
	slices.Sort(consulServices)
	return nomadChecks, consulServices
}

// enrichAllocationChecks reads check results only when a Nomad-provider
// check exists and the allocation is running. The read is forwarded to the
// allocation's client, which may be unreachable, so skipping it when there is
// nothing to report keeps the page fast for most jobs.
func (h *AllocationsHandler) enrichAllocationChecks(client *api.Client, alloc *api.Allocation, queryOpts *api.QueryOptions, detail *allocationspartials.AllocationDetail) {
	nomadChecks, consulServices := declaredServiceChecks(alloc)
	detail.ConsulCheckedServices = consulServices
	switch {
	case !nomadChecks:
		detail.ChecksState = allocationspartials.CheckStateNone
		return
	case alloc.ClientStatus != api.AllocClientStatusRunning:
		detail.ChecksState = allocationspartials.CheckStateNotRunning
		return
	}

	detail.ChecksState, detail.ServiceChecks = h.handler.fetchAllocationChecks(client, alloc.ID, queryOpts)
}

// fetchAllocationChecks reads one allocation's check results and classifies a
// failed read, so the allocation page and the service pages degrade the same
// way: denied and unavailable are states, not errors.
func (h *Handler) fetchAllocationChecks(client *api.Client, allocID string, queryOpts *api.QueryOptions) (string, []allocationspartials.AllocationServiceChecks) {
	results, err := client.Allocations().Checks(allocID, queryOpts)
	switch {
	case apiResponseHasStatus(err, http.StatusForbidden):
		h.logger.Warn("allocation checks read denied", "allocID", allocID, "error", err)
		return allocationspartials.CheckStateDenied, nil
	case err != nil:
		h.logger.Warn("failed to fetch allocation checks", "allocID", allocID, "error", err)
		return allocationspartials.CheckStateUnavailable, nil
	default:
		return allocationspartials.CheckStateReady, projectAllocationChecks(results)
	}
}

func projectAllocationChecks(results api.AllocCheckStatuses) []allocationspartials.AllocationServiceChecks {
	type serviceKey struct{ service, task string }
	groups := make(map[serviceKey][]allocationspartials.AllocationCheck)
	for _, result := range results {
		check := allocationspartials.AllocationCheck{
			Name:       result.Check,
			Mode:       result.Mode,
			Status:     result.Status,
			StatusCode: result.StatusCode,
			Output:     result.Output,
		}
		// A zero timestamp means the check has not run; leave it zero so the
		// page says so instead of showing 1970.
		if result.Timestamp > 0 {
			check.Timestamp = time.Unix(result.Timestamp, 0)
		}
		key := serviceKey{service: result.Service, task: result.Task}
		groups[key] = append(groups[key], check)
	}

	services := make([]allocationspartials.AllocationServiceChecks, 0, len(groups))
	for key, checks := range groups {
		slices.SortFunc(checks, func(left, right allocationspartials.AllocationCheck) int {
			return cmp.Or(cmp.Compare(left.Name, right.Name), cmp.Compare(left.Mode, right.Mode))
		})
		services = append(services, allocationspartials.AllocationServiceChecks{Service: key.service, Task: key.task, Checks: checks})
	}
	slices.SortFunc(services, func(left, right allocationspartials.AllocationServiceChecks) int {
		return cmp.Or(cmp.Compare(left.Service, right.Service), cmp.Compare(left.Task, right.Task))
	})
	return services
}
