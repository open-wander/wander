package components

import (
	"fmt"
	"strings"
	"time"
)

// UsagePoint is one aggregate resource sample remembered by the UI agent.
type UsagePoint struct {
	At          time.Time
	CPUPercent  float64
	MemoryBytes uint64
}

// The charts are drawn as server-rendered SVG so that they need no charting
// library and survive the live panel's periodic outerHTML swap without any
// client-side state.
const (
	usageChartWidth  = 600.0
	usageChartHeight = 120.0
	// usageChartMaxPoints bounds the markup sent on every poll.
	usageChartMaxPoints = 300
	// usageChartGap is how far apart two samples may be before the line is
	// broken. It is well above the 3 second poll so that browsers throttling
	// timers in background tabs (down to once a minute) still draw a line,
	// while time nobody was watching shows as a gap.
	usageChartGap = 90 * time.Second
)

// usageChart is the geometry for one series.
type usageChart struct {
	// Segments holds SVG polyline point lists, one per unbroken run.
	Segments []string
	Peak     string
	Latest   string
	Start    time.Time
	End      time.Time
}

func cpuUsageChart(points []UsagePoint) usageChart {
	return buildUsageChart(points, 1, func(p UsagePoint) float64 { return p.CPUPercent }, func(v float64) string {
		return fmt.Sprintf("%.1f%%", v)
	})
}

func memoryUsageChart(points []UsagePoint) usageChart {
	return buildUsageChart(points, 1024*1024, func(p UsagePoint) float64 { return float64(p.MemoryBytes) }, func(v float64) string {
		return FormatBinaryBytes(uint64(v))
	})
}

// buildUsageChart scales points into the SVG viewBox. floor keeps the y axis
// from collapsing when every value is zero.
func buildUsageChart(points []UsagePoint, floor float64, value func(UsagePoint) float64, format func(float64) string) usageChart {
	if len(points) == 0 {
		return usageChart{}
	}
	points = downsampleUsage(points, usageChartMaxPoints, value)
	peak := 0.0
	for _, p := range points {
		peak = max(peak, value(p))
	}
	start, end := points[0].At, points[len(points)-1].At
	chart := usageChart{
		Peak:   format(peak),
		Latest: format(value(points[len(points)-1])),
		Start:  start,
		End:    end,
	}
	// Headroom keeps the peak off the top edge of the frame.
	top := max(peak*1.1, floor)
	span := end.Sub(start).Seconds()

	var segment strings.Builder
	var first string
	count := 0
	flush := func() {
		if count == 1 {
			// A polyline with one point draws nothing; repeating the point
			// with round caps leaves a visible dot for an isolated sample.
			segment.WriteByte(' ')
			segment.WriteString(first)
		}
		if count > 0 {
			chart.Segments = append(chart.Segments, segment.String())
		}
		segment.Reset()
		count = 0
	}
	for i, p := range points {
		if i > 0 && p.At.Sub(points[i-1].At) > usageChartGap {
			flush()
		}
		x := usageChartWidth
		if span > 0 {
			x = p.At.Sub(start).Seconds() / span * usageChartWidth
		}
		y := usageChartHeight - value(p)/top*usageChartHeight
		coordinate := fmt.Sprintf("%.1f,%.1f", x, y)
		if count > 0 {
			segment.WriteByte(' ')
		} else {
			first = coordinate
		}
		segment.WriteString(coordinate)
		count++
	}
	flush()
	return chart
}

// downsampleUsage keeps at most limit points by splitting the time range into
// equal buckets and keeping the highest sample in each, so short spikes stay
// visible. Empty buckets stay empty, which preserves gaps.
func downsampleUsage(points []UsagePoint, limit int, value func(UsagePoint) float64) []UsagePoint {
	if len(points) <= limit || limit < 1 {
		return points
	}
	start := points[0].At
	span := points[len(points)-1].At.Sub(start)
	if span <= 0 {
		return points[len(points)-1:]
	}
	out := make([]UsagePoint, 0, limit)
	lastBucket := -1
	for _, p := range points {
		bucket := min(int(float64(p.At.Sub(start))/float64(span)*float64(limit)), limit-1)
		if bucket != lastBucket {
			out = append(out, p)
			lastBucket = bucket
			continue
		}
		if value(p) > value(out[len(out)-1]) {
			out[len(out)-1] = p
		}
	}
	return out
}

// FormatBinaryBytes formats a byte count with binary (IEC) units, for example
// "1.5 GiB".
func FormatBinaryBytes(bytes uint64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := uint64(unit), 0
	for value := bytes / unit; value >= unit; value /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(bytes)/float64(div), "KMGTPE"[exp])
}
