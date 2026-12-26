package handlers

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/components"
	"github.com/open-wander/wander/ui/templates/pages/allocations"
	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
)

// AllocationLogsHandler handles requests for allocation log streaming.
type AllocationLogsHandler struct {
	handler *Handler
}

// NewAllocationLogsHandler creates a new allocation logs handler.
func NewAllocationLogsHandler(h *Handler) *AllocationLogsHandler {
	return &AllocationLogsHandler{
		handler: h,
	}
}

// LogLine represents a single log line to send via SSE.
type LogLine struct {
	Timestamp string `json:"timestamp"`
	Message   string `json:"message"`
	Level     string `json:"level,omitempty"` // error, warn, info, debug
}

type allocationLogEvent struct {
	frame   *api.StreamFrame
	logType string
	err     error
}

type allocationLogPosition struct {
	follow bool
	offset int64
	origin string
}

// ServeHTTP handles log-related requests.
// Routes:
// - GET /ui/allocations/{id}/logs - Returns logs tab partial
// - GET /ui/allocations/{id}/{task}/logs - Returns logs tab with that task selected
// - GET /ui/allocations/{id}/logs/stream - SSE stream for real-time logs
func (h *AllocationLogsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	logsPath, ok := parseAllocationLogsPath(r.URL.Path)
	if !ok || !validGeneratedID(logsPath.allocID) {
		http.NotFound(w, r)
		return
	}
	// Checked before the selection and SSE setup so a refused stream never
	// writes event-stream headers or opens the upstream log stream.
	if !h.handler.authorizeAllocationTab(w, r, "logs") {
		return
	}
	if logsPath.stream {
		h.StreamLogs(w, r, logsPath.allocID)
		return
	}
	h.LogsTab(w, r, logsPath.allocID, logsPath.task)
}

// LogsTab renders the logs tab.
// For HTMX requests: returns just the partial (for tab switching)
// For full page loads: returns the allocation detail page with logs tab active
// A task named in the path wins over the task query parameter and must be
// one of the allocation's tasks when the task list could be read.
func (h *AllocationLogsHandler) LogsTab(w http.ResponseWriter, r *http.Request, allocID, pathTask string) {
	h.handler.logger.Debug("logs tab request", "allocID", allocID, "htmx", IsHTMXFromRequest(r))

	// Get task from query params or use first task
	task, logType, validSelection := allocationLogSelection(w, r)
	if !validSelection {
		return
	}

	// Get ACL token from request
	token := GetTokenFromRequest(r)

	// Get allocation details to get task list from Nomad API
	tasks := h.getTasksForAllocation(r, allocID, token)

	if pathTask != "" {
		if len(tasks) > 0 && !slices.Contains(tasks, pathTask) {
			h.handler.RenderNotFound(w, r, NotFoundError{
				Message:     fmt.Sprintf("Allocation %q has no task %q.", allocID, pathTask),
				RequestPath: r.URL.Path,
			})
			return
		}
		task = pathTask
	}
	task = selectAllocationTask(task, tasks)

	props := allocationspartials.LogsTabProps{
		AllocID:      allocID,
		Tasks:        tasks,
		SelectedTask: task,
		LogType:      logType,
	}

	// For HTMX requests, return just the partial
	if IsHTMXFromRequest(r) {
		err := RenderPartial(w, r, allocationspartials.LogsTabContent(props))
		if err != nil {
			h.handler.logger.Error("failed to render logs tab partial", "error", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		}
		return
	}

	// For full page loads, render the allocation detail page with logs tab active
	// The page's links and tab requests are built from the allocation, so it
	// is not rendered for an ID the cluster does not know.
	allocDetail, err := h.getAllocationDetailForLogs(r, allocID, token)
	if err != nil {
		h.handler.renderAllocationFetchError(w, r, allocID, err)
		return
	}
	allocDetail.ActiveTab = "logs"
	allocDetail.ActiveTabContent = allocationspartials.LogsTabContent(props)

	// Build layout props
	shortID := allocID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}

	breadcrumbs := []components.Breadcrumb{
		{Label: "Home", URL: "/ui/"},
	}
	if allocDetail.JobID != "" {
		breadcrumbs = append(breadcrumbs,
			components.Breadcrumb{Label: "Jobs", URL: scopedUIURL("/ui/jobs", GetNamespaceFromRequest(r), GetRegionFromRequest(r))},
			components.Breadcrumb{Label: allocDetail.JobID, URL: allocDetail.JobURL},
			components.Breadcrumb{Label: shortID, URL: "/ui/allocations/" + allocID},
			components.Breadcrumb{Label: "Logs", URL: ""},
		)
	} else {
		breadcrumbs = append(breadcrumbs,
			components.Breadcrumb{Label: "Allocations", URL: "/ui/allocations"},
			components.Breadcrumb{Label: shortID, URL: "/ui/allocations/" + allocID},
			components.Breadcrumb{Label: "Logs", URL: ""},
		)
	}

	layoutProps := h.handler.BaseLayoutProps(r,
		"Logs - Allocation "+shortID+" - Wander",
		"Allocation logs for "+allocID,
		"/ui/allocations/"+allocID+"/logs",
		breadcrumbs,
	)

	err = Render(w, r,
		allocations.Detail(layoutProps, allocDetail),
		allocationspartials.LogsTabContent(props),
	)
	if err != nil {
		h.handler.logger.Error("failed to render logs page", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// StreamLogs handles SSE streaming of allocation logs.
func (h *AllocationLogsHandler) StreamLogs(w http.ResponseWriter, r *http.Request, allocID string) {
	task, logType, validSelection := allocationLogSelection(w, r)
	if !validSelection {
		return
	}

	position, err := parseAllocationLogPosition(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	h.handler.logger.Debug("starting log stream",
		"allocID", allocID,
		"task", task,
		"type", logType,
		"follow", position.follow,
		"offset", position.offset,
		"origin", position.origin,
	)

	// Validate required parameters
	if task == "" {
		h.handler.logger.Warn("log stream missing task parameter", "allocID", allocID)
		http.Error(w, "Missing required parameter: task", http.StatusBadRequest)
		return
	}

	// Create SSE handler
	sse, err := NewSSEHandler(w, r)
	if err != nil {
		h.handler.logger.Error("failed to create SSE handler", "error", err)
		http.Error(w, "Unable to start the log stream", http.StatusInternalServerError)
		return
	}
	defer sse.Close()

	// Get ACL token from request
	token := GetTokenFromRequest(r)

	// Stream logs from Nomad API
	h.streamLogsFromNomad(sse, r, allocID, task, logType, position.follow, position.offset, position.origin, token)
}

func parseAllocationLogPosition(r *http.Request) (allocationLogPosition, error) {
	position := allocationLogPosition{follow: true, origin: "end"}
	query := r.URL.Query()

	if value := query.Get("follow"); value != "" {
		switch value {
		case "true":
			position.follow = true
		case "false":
			position.follow = false
		default:
			return allocationLogPosition{}, fmt.Errorf("invalid follow: expected true or false")
		}
	}

	if value := query.Get("offset"); value != "" {
		offset, err := strconv.ParseInt(value, 10, 64)
		if err != nil || offset < 0 {
			return allocationLogPosition{}, fmt.Errorf("invalid offset: expected a non-negative integer")
		}
		position.offset = offset
	}

	if value := query.Get("origin"); value != "" {
		position.origin = value
	}
	if position.origin != "start" && position.origin != "end" {
		return allocationLogPosition{}, fmt.Errorf("invalid origin: expected start or end")
	}

	return position, nil
}

func normalizeLogType(logType string) (string, bool) {
	if logType == "" {
		return api.FSLogNameStdout, true
	}
	switch logType {
	case api.FSLogNameStdout, api.FSLogNameStderr, "both":
		return logType, true
	default:
		return "", false
	}
}

func allocationLogSelection(w http.ResponseWriter, r *http.Request) (task, logType string, valid bool) {
	logType, valid = normalizeLogType(r.URL.Query().Get("type"))
	if !valid {
		http.Error(w, "Invalid log type: expected stdout, stderr, or both", http.StatusBadRequest)
		return "", "", false
	}
	return r.URL.Query().Get("task"), logType, true
}

// streamLogsFromNomad streams logs from the Nomad API via SSE.
func (h *AllocationLogsHandler) streamLogsFromNomad(sse *SSEHandler, r *http.Request, allocID, task, logType string, follow bool, offset int64, origin string, token string) {
	client := h.handler.NomadClientForRequest(r)
	if client == nil {
		h.handler.logger.Error("no Nomad client available for log streaming")
		_ = sse.WriteJSON("error", map[string]string{
			"message": "Wander client not available",
		})
		return
	}

	// Build query options with ACL token
	queryOpts := allocationQueryOptions(r, token)

	// Fetch allocation info
	alloc, _, err := client.Allocations().Info(allocID, queryOpts)
	if err != nil {
		h.handler.logger.Error("failed to fetch allocation for log streaming", "allocID", allocID, "error", err)
		_ = sse.WriteJSON("error", map[string]string{
			"message": "Unable to fetch the allocation for log streaming",
		})
		return
	}

	// Use a child context so every upstream stream is stopped if any stream or
	// the browser connection fails.
	ctx, stopStreams := context.WithCancel(r.Context())
	defer stopStreams()

	logTypes := []string{logType}
	if logType == "both" {
		logTypes = []string{api.FSLogNameStdout, api.FSLogNameStderr}
	}

	events := make(chan allocationLogEvent, len(logTypes)*2)
	var streams sync.WaitGroup
	for _, streamType := range logTypes {
		// The upstream request carries the context too: cancelling is only
		// noticed between frames, and a quiet log sends none.
		frames, errs := client.AllocFS().Logs(alloc, follow, task, streamType, origin, offset, ctx.Done(), queryOpts.WithContext(ctx))
		streams.Add(1)
		go func(streamType string, frames <-chan *api.StreamFrame, errs <-chan error) {
			defer streams.Done()
			forwardAllocationLogStream(ctx, streamType, frames, errs, events)
		}(streamType, frames, errs)
	}
	go func() {
		streams.Wait()
		close(events)
	}()

	h.handler.logger.Debug("log stream connected to Nomad API",
		"allocID", allocID,
		"task", task,
		"type", logType,
		"follow", follow,
	)

	// Process the merged stdout/stderr events. A single selected stream uses
	// the same path, keeping reconnect and error behavior consistent.
	for {
		select {
		case <-ctx.Done():
			h.handler.logger.Debug("log stream client disconnected", "allocID", allocID)
			return

		case <-sse.Done():
			h.handler.logger.Debug("log stream SSE handler closed", "allocID", allocID)
			return

		case event, ok := <-events:
			if !ok {
				h.handler.logger.Debug("log streams closed", "allocID", allocID)
				status := ""
				if follow {
					latest, _, statusErr := client.Allocations().Info(allocID, queryOpts)
					if statusErr != nil {
						h.handler.logger.Warn("failed to classify closed live log stream", "allocID", allocID, "error", statusErr)
						return
					}
					status = latest.ClientStatus
				}
				switch allocationLogEndEvent(follow, status) {
				case "complete":
					_ = sse.WriteJSON("complete", map[string]string{"mode": origin, "status": status})
				case "restart":
					_ = sse.WriteJSON("restart", map[string]string{"reason": "task-stream-ended", "status": status})
				}
				return
			}

			if event.err != nil {
				h.handler.logger.Error("log stream error from Wander", "allocID", allocID, "type", event.logType, "error", event.err)
				_ = sse.WriteJSON("error", map[string]string{
					"message": "The allocation log stream ended unexpectedly",
				})
				return
			}

			if event.frame == nil || event.frame.IsHeartbeat() {
				continue
			}

			line := h.logLineFromFrame(event.frame, event.logType)
			if err := sse.WriteJSON("log", line); err != nil {
				h.handler.logger.Debug("log stream write error", "error", err, "allocID", allocID)
				return
			}
		}
	}
}

func allocationLogEndEvent(follow bool, clientStatus string) string {
	if !follow {
		return "complete"
	}
	switch clientStatus {
	case api.AllocClientStatusComplete, api.AllocClientStatusFailed, api.AllocClientStatusLost:
		return "complete"
	case api.AllocClientStatusPending, api.AllocClientStatusRunning:
		return "restart"
	default:
		return ""
	}
}

func forwardAllocationLogStream(ctx context.Context, logType string, frames <-chan *api.StreamFrame, errs <-chan error, events chan<- allocationLogEvent) {
	for frames != nil || errs != nil {
		select {
		case <-ctx.Done():
			return
		case frame, ok := <-frames:
			if !ok {
				return
			}
			select {
			case events <- allocationLogEvent{frame: frame, logType: logType}:
			case <-ctx.Done():
				return
			}
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if err == nil {
				continue
			}
			select {
			case events <- allocationLogEvent{logType: logType, err: err}:
			case <-ctx.Done():
			}
			return
		}
	}
}

func (h *AllocationLogsHandler) logLineFromFrame(frame *api.StreamFrame, logType string) LogLine {
	message := string(frame.Data)
	for _, b := range frame.Data {
		if b < 32 && b != '\n' && b != '\r' && b != '\t' {
			message = base64.StdEncoding.EncodeToString(frame.Data)
			break
		}
	}

	level := h.detectLogLevel(message)
	if level == "" && logType == api.FSLogNameStderr {
		level = "error"
	}
	return LogLine{
		Timestamp: "",
		Message:   message,
		Level:     level,
	}
}

// detectLogLevel attempts to detect log level from message content.
func (h *AllocationLogsHandler) detectLogLevel(msg string) string {
	msgLower := strings.ToLower(msg)
	if strings.Contains(msgLower, "[error]") || strings.Contains(msgLower, "error") {
		return "error"
	}
	if strings.Contains(msgLower, "[warn]") || strings.Contains(msgLower, "warning") {
		return "warn"
	}
	if strings.Contains(msgLower, "[debug]") {
		return "debug"
	}
	if strings.Contains(msgLower, "[info]") {
		return "info"
	}
	return ""
}

// getAllocationDetailForLogs fetches allocation details needed for the logs page.
// Returns a minimal allocation detail structure for template rendering.
func (h *AllocationLogsHandler) getAllocationDetailForLogs(r *http.Request, allocID, token string) (allocationspartials.AllocationDetail, error) {
	client := h.handler.NomadClientForRequest(r)
	if client == nil {
		return allocationspartials.AllocationDetail{}, errors.New("Wander API client is unavailable")
	}

	queryOpts := allocationQueryOptions(r, token)

	alloc, _, err := client.Allocations().Info(allocID, queryOpts)
	if err != nil {
		return allocationspartials.AllocationDetail{}, err
	}

	// Build task list
	tasks := make([]allocationspartials.TaskStatus, 0, len(alloc.TaskStates))
	for taskName, taskState := range alloc.TaskStates {
		tasks = append(tasks, allocationspartials.TaskStatus{
			Name:      taskName,
			State:     taskState.State,
			Failed:    taskState.Failed,
			StartedAt: taskState.StartedAt.Local(),
			Restarts:  taskState.Restarts,
		})
	}
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].Name < tasks[j].Name
	})

	return allocationspartials.AllocationDetail{
		ID:        alloc.ID,
		JobID:     alloc.JobID,
		TaskGroup: alloc.TaskGroup,
		NodeID:    alloc.NodeID,
		NodeName:  alloc.NodeName,
		Status:    alloc.ClientStatus,
		Tasks:     tasks,
		JobURL:    scopedUIURL("/ui/jobs/"+url.PathEscape(alloc.JobID), alloc.Namespace, queryOpts.Region),
		NodeURL:   scopedUIURL("/ui/clients/"+url.PathEscape(alloc.NodeID), alloc.Namespace, queryOpts.Region),
	}, nil
}

// getTasksForAllocation returns the list of tasks for an allocation.
// Fetches from Nomad API and returns task names.
func (h *AllocationLogsHandler) getTasksForAllocation(r *http.Request, allocID, token string) []string {
	client := h.handler.NomadClientForRequest(r)
	if client == nil {
		h.handler.logger.Warn("no Nomad client available for task list")
		return []string{}
	}

	queryOpts := allocationQueryOptions(r, token)

	alloc, _, err := client.Allocations().Info(allocID, queryOpts)
	if err != nil {
		h.handler.logger.Error("failed to fetch allocation for task list", "allocID", allocID, "error", err)
		return []string{}
	}

	// Extract task names from TaskStates
	tasks := make([]string, 0, len(alloc.TaskStates))
	for taskName := range alloc.TaskStates {
		tasks = append(tasks, taskName)
	}

	// Sort for consistent display
	sort.Strings(tasks)

	return tasks
}

func allocationQueryOptions(r *http.Request, token string) *api.QueryOptions {
	return &api.QueryOptions{
		Namespace: GetNamespaceFromRequest(r),
		Region:    GetRegionFromRequest(r),
		AuthToken: token,
	}
}
