package handlers

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
)

// canExecInNamespace makes the same decision as the allocation exec tab, so
// the job and task-group pages never offer an action that tab would refuse.
// No permissions in the context means token validation did not run, which
// the allocation page also treats as allowed and leaves to the API.
func canExecInNamespace(r *http.Request, namespace string) bool {
	perms := GetPermissionsFromRequest(r)
	return perms == nil || perms.CanExec(namespace)
}

// projectExecTargets lists every running task on a running allocation,
// optionally limited to one task group. Tasks that have finished, such as
// prestart hooks, are left out because exec into them would fail.
func projectExecTargets(allocations []*api.AllocationListStub, group, namespace, region string) []allocationspartials.ExecTarget {
	var targets []allocationspartials.ExecTarget
	for _, allocation := range allocations {
		if allocation == nil || allocation.ClientStatus != api.AllocClientStatusRunning {
			continue
		}
		if group != "" && allocation.TaskGroup != group {
			continue
		}
		for task, state := range allocation.TaskStates {
			if state == nil || state.State != "running" {
				continue
			}
			targets = append(targets, allocationspartials.ExecTarget{
				TaskGroup:    allocation.TaskGroup,
				Task:         task,
				AllocID:      allocation.ID,
				AllocShortID: shortIdentifier(allocation.ID),
				AllocName:    allocation.Name,
				NodeName:     allocation.NodeName,
				URL:          allocationExecURL(allocation.ID, task, namespace, region),
			})
		}
	}
	slices.SortFunc(targets, func(a, b allocationspartials.ExecTarget) int {
		return cmp.Or(
			strings.Compare(a.TaskGroup, b.TaskGroup),
			strings.Compare(a.Task, b.Task),
			strings.Compare(a.AllocName, b.AllocName),
			strings.Compare(a.AllocID, b.AllocID),
		)
	})
	return targets
}

func allocationExecURL(allocID, task, namespace, region string) string {
	return scopedSearchResultURL("/ui/allocations/"+url.PathEscape(allocID)+"/exec", namespace, region, "task", task)
}

// jobOffersExec limits the job-level action to long-running job types.
// Batch work is usually short-lived, so its allocations are reached from the
// allocation and task-group pages instead.
func jobOffersExec(jobType string) bool {
	return jobType == api.JobTypeService || jobType == api.JobTypeSystem
}
