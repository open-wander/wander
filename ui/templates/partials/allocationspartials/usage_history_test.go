package allocationspartials

import (
	"context"
	"strings"
	"testing"
	"time"
)

func usagePoints(start time.Time, offsets []time.Duration, cpu []float64) []UsagePoint {
	points := make([]UsagePoint, len(offsets))
	for i, offset := range offsets {
		points[i] = UsagePoint{At: start.Add(offset), CPUPercent: cpu[i], MemoryBytes: uint64(cpu[i]) * 1024 * 1024}
	}
	return points
}

func TestCPUUsageChart(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := []struct {
		name         string
		offsets      []time.Duration
		cpu          []float64
		wantSegments []string
		wantPeak     string
		wantLatest   string
	}{
		{
			name:         "empty history has no geometry",
			wantSegments: nil,
		},
		{
			// The axis tops out a tenth above the peak: 110 maps to 121.
			name:         "continuous samples form one line scaled to the peak",
			offsets:      []time.Duration{0, 3 * time.Second, 6 * time.Second},
			cpu:          []float64{0, 110, 55},
			wantSegments: []string{"0.0,120.0 300.0,10.9 600.0,65.5"},
			wantPeak:     "110.0%", wantLatest: "55.0%",
		},
		{
			name:         "time nobody watched breaks the line",
			offsets:      []time.Duration{0, 3 * time.Second, 10 * time.Minute},
			cpu:          []float64{0, 0, 0},
			wantSegments: []string{"0.0,120.0 3.0,120.0", "600.0,120.0 600.0,120.0"},
			wantPeak:     "0.0%", wantLatest: "0.0%",
		},
		{
			name:         "a single sample is drawn as a dot",
			offsets:      []time.Duration{0},
			cpu:          []float64{0},
			wantSegments: []string{"600.0,120.0 600.0,120.0"},
			wantPeak:     "0.0%", wantLatest: "0.0%",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chart := cpuUsageChart(usagePoints(start, tc.offsets, tc.cpu))
			if strings.Join(chart.Segments, "|") != strings.Join(tc.wantSegments, "|") {
				t.Fatalf("segments = %q, want %q", chart.Segments, tc.wantSegments)
			}
			if chart.Peak != tc.wantPeak || chart.Latest != tc.wantLatest {
				t.Fatalf("peak %q latest %q, want %q and %q", chart.Peak, chart.Latest, tc.wantPeak, tc.wantLatest)
			}
		})
	}
}

func TestDownsampleUsageBoundsPointsAndKeepsSpikes(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	points := make([]UsagePoint, 1800)
	for i := range points {
		points[i] = UsagePoint{At: start.Add(time.Duration(i) * 2 * time.Second), CPUPercent: 1}
	}
	points[901].CPUPercent = 250

	got := downsampleUsage(points, usageChartMaxPoints, func(p UsagePoint) float64 { return p.CPUPercent })
	if len(got) > usageChartMaxPoints {
		t.Fatalf("downsampled to %d points, limit %d", len(got), usageChartMaxPoints)
	}
	spike := false
	for i, p := range got {
		spike = spike || p.CPUPercent == 250
		if i > 0 && !got[i-1].At.Before(p.At) {
			t.Fatalf("downsampled points out of order at %d", i)
		}
	}
	if !spike {
		t.Fatal("downsampling hid the spike")
	}
	if chart := cpuUsageChart(points); chart.Peak != "250.0%" {
		t.Fatalf("chart peak = %q", chart.Peak)
	}
}

func TestUsageHistoryChartsRender(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var output strings.Builder
	points := usagePoints(start, []time.Duration{0, 3 * time.Second}, []float64{10, 20})
	if err := UsageHistoryCharts(points).Render(context.Background(), &output); err != nil {
		t.Fatalf("render: %v", err)
	}
	html := output.String()
	for _, want := range []string{
		`data-usage-chart="cpu"`, `data-usage-chart="memory"`, "latest 20.0%, peak 20.0%",
		"latest 20.0 MiB, peak 20.0 MiB", `aria-label="CPU usage from 03:04:05 to 03:04:08, peak 20.0%"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("rendered charts missing %q:\n%s", want, html)
		}
	}
}
