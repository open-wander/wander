// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package profile is meant to be a near identical implemenation of
// https://golang.org/src/net/http/pprof/pprof.go
// It's purpose is to provide a way to accommodate the RPC endpoint style
// we use instead of traditional http handlers.

package pprof

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
	"strings"
	"time"

	"github.com/open-wander/wander/command/agent/redact"
)

type ReqType string

const (
	CmdReq    ReqType = "cmdline"
	CPUReq    ReqType = "cpu"
	TraceReq  ReqType = "trace"
	LookupReq ReqType = "lookup"

	ErrProfileNotFoundPrefix = "Pprof profile not found profile:"
)

// NewErrProfileNotFound returns a new error caused by a pprof.Lookup
// profile not being found
func NewErrProfileNotFound(profile string) error {
	return fmt.Errorf("%s %s", ErrProfileNotFoundPrefix, profile)
}

// IsErrProfileNotFound returns whether the error is due to a pprof profile
// being invalid
func IsErrProfileNotFound(err error) bool {
	return err != nil && strings.Contains(err.Error(), ErrProfileNotFoundPrefix)
}

// Cmdline responds with the running program's
// command line, with arguments separated by NUL bytes and the values of secret
// flags hidden.
func Cmdline() ([]byte, map[string]string, error) {
	var buf bytes.Buffer
	fmt.Fprint(&buf, strings.Join(redact.Args(os.Args), "\x00"))

	return buf.Bytes(),
		map[string]string{
			"X-Content-Type-Options": "nosniff",
			"Content-Type":           "text/plain; charset=utf-8",
		}, nil
}

// Profile generates a pprof.Profile report for the given profile name
// see runtime/pprof/pprof.go for available profiles.
func Profile(profile string, debug, gc int) ([]byte, map[string]string, error) {
	p := pprof.Lookup(profile)
	if p == nil {
		return nil, nil, NewErrProfileNotFound(profile)
	}

	if profile == "heap" && gc > 0 {
		runtime.GC()
	}

	var buf bytes.Buffer
	if err := p.WriteTo(&buf, debug); err != nil {
		return nil, nil, err
	}

	headers := map[string]string{
		"X-Content-Type-Options": "nosniff",
	}
	if debug != 0 {
		headers["Content-Type"] = "text/plain; charset=utf-8"
	} else {
		headers["Content-Type"] = "application/octet-stream"
		headers["Content-Disposition"] = fmt.Sprintf(`attachment; filename="%s"`, profile)
	}
	return buf.Bytes(), headers, nil
}

// MaxCaptureSeconds is the longest CPU profile or trace that one request can
// ask for. A capture is held in memory and is not stopped when its caller goes
// away.
const MaxCaptureSeconds = 600

// maxTraceBytes bounds a trace, which grows with how busy the agent is.
const maxTraceBytes = 256 << 20

// limitedBuffer keeps at most limit bytes and calls full when more arrive.
type limitedBuffer struct {
	data     bytes.Buffer
	limit    int
	exceeded bool
	full     func()
}

// Write accepts everything, because the tracer does not handle a failed write,
// but keeps nothing once the limit has been reached.
func (b *limitedBuffer) Write(p []byte) (int, error) {
	if !b.exceeded && b.data.Len()+len(p) <= b.limit {
		return b.data.Write(p)
	}
	b.exceeded = true
	b.full()
	return len(p), nil
}

func checkCaptureSeconds(sec int) error {
	if sec > MaxCaptureSeconds {
		return fmt.Errorf("profile duration of %d seconds is longer than the limit of %d seconds", sec, MaxCaptureSeconds)
	}
	return nil
}

// CPUProfile generates a CPU Profile for a given duration
func CPUProfile(ctx context.Context, sec int) ([]byte, map[string]string, error) {
	if sec <= 0 {
		sec = 1
	}
	if err := checkCaptureSeconds(sec); err != nil {
		return nil, nil, err
	}

	var buf bytes.Buffer
	if err := pprof.StartCPUProfile(&buf); err != nil {
		return nil, nil, err
	}

	sleep(ctx, time.Duration(sec)*time.Second)

	pprof.StopCPUProfile()

	return buf.Bytes(),
		map[string]string{
			"X-Content-Type-Options": "nosniff",
			"Content-Type":           "application/octet-stream",
			"Content-Disposition":    `attachment; filename="profile"`,
		}, nil
}

// Trace runs a trace profile for a given duration
func Trace(ctx context.Context, sec int) ([]byte, map[string]string, error) {
	if sec <= 0 {
		sec = 1
	}

	if err := checkCaptureSeconds(sec); err != nil {
		return nil, nil, err
	}

	// A full buffer ends the capture early.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	buf := &limitedBuffer{limit: maxTraceBytes, full: stop}
	if err := trace.Start(buf); err != nil {
		return nil, nil, err
	}

	sleep(ctx, time.Duration(sec)*time.Second)

	// Stop returns once the tracer has made its last write.
	trace.Stop()

	if buf.exceeded {
		return nil, nil, fmt.Errorf("trace is larger than the limit of %d bytes: ask for a shorter duration", maxTraceBytes)
	}

	return buf.data.Bytes(),
		map[string]string{
			"X-Content-Type-Options": "nosniff",
			"Content-Type":           "application/octet-stream",
			"Content-Disposition":    `attachment; filename="trace"`,
		}, nil
}

func sleep(ctx context.Context, d time.Duration) {
	// Sleep until duration is met or ctx is cancelled
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}
