package handlers

import (
	"slices"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
)

// Handlers that share the /ui/allocations/ prefix.
const (
	allocationRouteDetail = "detail"
	allocationRouteLogs   = "logs"
	allocationRouteExec   = "exec"
)

// allocationDetailTabs are the static segments after an allocation ID. They
// win over a task of the same name, as static routes did in the baseline UI.
var allocationDetailTabs = []string{"tasks", "exec", "files", "raw", "stats"}

// allocationRouteHandler picks the handler for an /ui/allocations/ path. Logs
// are matched by whole segment so that a file path such as
// /{id}/{task}/fs/alloc/logs, or a task whose name starts with "logs", still
// reaches the allocation page.
func allocationRouteHandler(path string) string {
	if strings.Contains(path, "/exec/ws") {
		return allocationRouteExec
	}
	if _, ok := parseAllocationLogsPath(path); ok {
		return allocationRouteLogs
	}
	return allocationRouteDetail
}

// allocationLogsPath is a parsed logs URL.
type allocationLogsPath struct {
	allocID string
	// task is set only when the path names it.
	task   string
	stream bool
}

// parseAllocationLogsPath accepts /{id}/logs, /{id}/logs/stream and the
// per-task /{id}/{task}/logs. Task names cannot contain slashes, so the
// segment before "logs" is always the whole name.
func parseAllocationLogsPath(path string) (allocationLogsPath, bool) {
	rest, found := strings.CutPrefix(path, "/ui/allocations/")
	if !found {
		return allocationLogsPath{}, false
	}
	parts := strings.Split(strings.TrimSuffix(rest, "/"), "/")
	if parts[0] == "" {
		return allocationLogsPath{}, false
	}
	switch {
	case len(parts) == 2 && parts[1] == "logs":
		return allocationLogsPath{allocID: parts[0]}, true
	case len(parts) == 3 && parts[1] == "logs" && parts[2] == "stream":
		return allocationLogsPath{allocID: parts[0], stream: true}, true
	case len(parts) == 3 && parts[1] != "" && parts[2] == "logs":
		return allocationLogsPath{allocID: parts[0], task: parts[1]}, true
	}
	return allocationLogsPath{}, false
}

// allocationTaskSpecs returns the job's definition of each task in the
// allocation's group, keyed by task name.
func allocationTaskSpecs(alloc *api.Allocation) map[string]*api.Task {
	specs := make(map[string]*api.Task)
	if alloc == nil || alloc.Job == nil {
		return specs
	}
	for _, group := range alloc.Job.TaskGroups {
		if group == nil || group.Name == nil || *group.Name != alloc.TaskGroup {
			continue
		}
		for _, task := range group.Tasks {
			if task != nil {
				specs[task.Name] = task
			}
		}
		break
	}
	return specs
}

// allocationTaskVolumeMounts projects the task's volume mounts in job order.
// An unset read_only defaults to false, as job canonicalisation sets it.
func allocationTaskVolumeMounts(task *api.Task) []allocationspartials.TaskVolumeMount {
	if task == nil {
		return nil
	}
	var mounts []allocationspartials.TaskVolumeMount
	for _, mount := range task.VolumeMounts {
		if mount == nil {
			continue
		}
		var projected allocationspartials.TaskVolumeMount
		if mount.Volume != nil {
			projected.Volume = *mount.Volume
		}
		if mount.Destination != nil {
			projected.Destination = *mount.Destination
		}
		if mount.ReadOnly != nil {
			projected.ReadOnly = *mount.ReadOnly
		}
		mounts = append(mounts, projected)
	}
	return mounts
}

// scopeAllocationDetailToTask narrows the detail to the named task for a task
// URL. It reports false when the allocation has no such task.
func scopeAllocationDetailToTask(detail *allocationspartials.AllocationDetail, task string) bool {
	index := slices.IndexFunc(detail.Tasks, func(status allocationspartials.TaskStatus) bool {
		return status.Name == task
	})
	if index == -1 {
		return false
	}
	detail.Tasks = detail.Tasks[index : index+1]
	detail.TaskView = task
	return true
}
