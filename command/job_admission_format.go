// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"strings"

	"github.com/open-wander/wander/api"
)

// formatJobAdmission renders what the external admission controllers did to one
// job version. It names fields and violation codes and never their values: a
// reader holding read-job is not necessarily one who may read a template, an
// environment variable or a dispatch payload.
func formatJobAdmission(admission *api.JobAdmission) string {
	if admission == nil || admission.Record == nil {
		return "No admission controller ran over this version of the job."
	}
	record := admission.Record

	var out []string
	out = append(out, "[bold]Admission[reset]")
	out = append(out, formatKV([]string{
		fmt.Sprintf("Job|%s", record.JobID),
		fmt.Sprintf("Namespace|%s", record.Namespace),
		fmt.Sprintf("Version|%d", record.Version),
		fmt.Sprintf("Operation|%s", record.Operation),
		fmt.Sprintf("Request ID|%s", record.RequestID),
		fmt.Sprintf("Caller|%s", formatAdmissionCaller(record.Caller)),
		fmt.Sprintf("Configuration|%s", orNone(record.Fingerprint)),
		fmt.Sprintf("Duration|%s", record.Duration),
	}))

	out = append(out, "", "[bold]Controllers[reset]")
	controllers := []string{"Name|Result|Failure Policy|Duration|Changes|Violations"}
	for _, c := range record.Controllers {
		if c == nil {
			continue
		}
		controllers = append(controllers, fmt.Sprintf("%s|%s|%s|%s|%s|%s",
			c.Name,
			c.Result,
			c.FailurePolicy,
			c.Duration,
			countWithDropped(len(c.Changes), c.ChangesDropped),
			countWithDropped(len(c.Violations), c.ViolationsDropped)))
	}
	out = append(out, formatList(controllers))
	if record.ControllersDropped > 0 {
		out = append(out, fmt.Sprintf(
			"%d further controllers were left out of this record because it was too large.",
			record.ControllersDropped))
	}

	codes := map[string][]string{}
	for _, c := range record.Controllers {
		if c != nil && len(c.Violations) > 0 {
			codes[c.Name] = c.Violations
		}
	}
	if len(codes) > 0 {
		out = append(out, "", "[bold]Violations[reset]")
		violations := []string{"Controller|Code"}
		for _, c := range record.Controllers {
			for _, code := range codes[c.Name] {
				violations = append(violations, fmt.Sprintf("%s|%s", c.Name, code))
			}
		}
		out = append(out, formatList(violations))
	}

	out = append(out, "", "[bold]Changed Fields[reset]")
	if len(admission.Changes) == 0 {
		out = append(out, "The controllers changed nothing about this job version.")
	} else {
		changes := []string{"Field|Change|Controller"}
		for _, change := range admission.Changes {
			changes = append(changes, fmt.Sprintf("%s|%s|%s",
				change.Path, change.Kind, change.Controller))
		}
		out = append(out, formatList(changes))
		out = append(out, "", "Field values are not recorded, only which fields changed.")
	}

	return strings.Join(out, "\n")
}

// formatAdmissionCaller says who asked, without saying anything that could be
// used to authenticate as them.
func formatAdmissionCaller(caller *api.AdmissionCaller) string {
	if caller == nil {
		return "<none>"
	}
	switch caller.Kind {
	case api.AdmissionCallerACLDisabled:
		return "ACLs disabled"
	case api.AdmissionCallerAnonymous:
		return "anonymous"
	case api.AdmissionCallerACLToken:
		// Which token it was is in the server log, not in the record.
		return "ACL token"
	case api.AdmissionCallerWorkload:
		job := caller.JobID
		if caller.Namespace != "" {
			// Named because a workload may hold permission in a namespace
			// other than its own, and then the record's namespace is not the
			// caller's.
			job = caller.Namespace + "/" + caller.JobID
		}
		parts := []string{"workload", job}
		if caller.TaskName != "" {
			parts = append(parts, caller.TaskName)
		}
		if caller.AllocID != "" {
			parts = append(parts, caller.AllocID)
		}
		return strings.Join(parts, " ")
	default:
		return caller.Kind
	}
}

// countWithDropped reports how many of something there are, saying so when the
// record's caps cut some of them.
func countWithDropped(kept, dropped int) string {
	if dropped == 0 {
		return fmt.Sprintf("%d", kept)
	}
	return fmt.Sprintf("%d (+%d not recorded)", kept, dropped)
}

func orNone(value string) string {
	if value == "" {
		return "<none>"
	}
	return value
}

// formatPlanAdmission is the short summary of a dry run's admission, printed
// beside the plan diff. It is empty when no controller was asked, so a cluster
// with none configured plans exactly as it did before.
func formatPlanAdmission(admission *api.JobAdmission) string {
	if admission == nil || admission.Record == nil {
		return ""
	}

	var out []string
	out = append(out, "[bold]Admission controllers:[reset]")

	for _, c := range admission.Record.Controllers {
		if c == nil {
			continue
		}
		line := fmt.Sprintf("%s: %s", c.Name, c.Result)
		if len(c.Violations) > 0 {
			line = fmt.Sprintf("%s (%s)", line, strings.Join(c.Violations, ", "))
		}
		out = append(out, "  "+line)
	}

	if len(admission.Changes) == 0 {
		out = append(out, "", "The controllers would change nothing about this job.")
		return strings.Join(out, "\n")
	}

	out = append(out, "", fmt.Sprintf(
		"%d %s of the diff above %s the controllers' doing:",
		len(admission.Changes),
		englishPlural(len(admission.Changes), "field", "fields"),
		englishPlural(len(admission.Changes), "is", "are")))
	changes := []string{"Field|Change|Controller"}
	for _, change := range admission.Changes {
		changes = append(changes, fmt.Sprintf("%s|%s|%s",
			change.Path, change.Kind, change.Controller))
	}
	out = append(out, formatList(changes))

	return strings.Join(out, "\n")
}
