package components

// CheckStatusLabel words a service check status so it is readable without
// the badge colour. Unknown statuses are shown as reported rather than mapped.
func CheckStatusLabel(status string) string {
	switch status {
	case "success":
		return "Healthy"
	case "failure":
		return "Unhealthy"
	case "pending":
		return "Pending"
	default:
		return status
	}
}

// CheckStatusVariant maps a service check status to a Badge variant.
func CheckStatusVariant(status string) string {
	switch status {
	case "success":
		return "success"
	case "failure":
		return "error"
	case "pending":
		return "warning"
	default:
		return "neutral"
	}
}
