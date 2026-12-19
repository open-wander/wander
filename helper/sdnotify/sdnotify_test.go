// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package sdnotify

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// listen opens a datagram socket standing in for systemd's. It lives under
// /tmp because the platform temporary directory can exceed the socket path
// limit on macOS.
func listen(t *testing.T) (string, *net.UnixConn) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "sdn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	path := filepath.Join(dir, "notify.sock")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return path, conn
}

func receive(t *testing.T, conn *net.UnixConn) string {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1024)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("no message from notifier: %v", err)
	}
	return string(buf[:n])
}

func TestNotifier_SendsStates(t *testing.T) {
	path, conn := listen(t)
	t.Setenv(EnvSocket, path)

	n := FromEnv()
	if !n.Enabled() {
		t.Fatal("notifier with a socket reports disabled")
	}

	cases := []struct {
		name string
		send func() error
		want string
	}{
		{"ready", n.Ready, "READY=1"},
		{"stopping", n.Stopping, "STOPPING=1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.send(); err != nil {
				t.Fatal(err)
			}
			if got := receive(t, conn); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("reloading", func(t *testing.T) {
		if err := n.Reloading(); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(receive(t, conn), "\n")
		if lines[0] != "RELOADING=1" {
			t.Fatalf("first line %q, want RELOADING=1", lines[0])
		}
		_, hasClock := monotonicUsec()
		if hasClock {
			if len(lines) != 2 || !strings.HasPrefix(lines[1], "MONOTONIC_USEC=") {
				t.Fatalf("missing MONOTONIC_USEC: %q", lines)
			}
		} else if len(lines) != 1 {
			t.Fatalf("unexpected extra lines: %q", lines)
		}
	})
}

func TestFromEnv_UnsetsSocket(t *testing.T) {
	t.Setenv(EnvSocket, "/run/systemd/notify")
	FromEnv()
	if v, ok := os.LookupEnv(EnvSocket); ok {
		t.Fatalf("%s still set to %q; tasks would inherit it", EnvSocket, v)
	}
}

func TestNotifier_DisabledSendsNothing(t *testing.T) {
	t.Setenv(EnvSocket, "")
	for _, n := range []*Notifier{nil, {}, FromEnv()} {
		if n.Enabled() {
			t.Fatal("notifier without a socket reports enabled")
		}
		for _, send := range []func() error{n.Ready, n.Reloading, n.Stopping} {
			if err := send(); err != nil {
				t.Fatalf("disabled notifier returned %v", err)
			}
		}
	}
}

func TestNotifier_MissingSocketErrors(t *testing.T) {
	n := &Notifier{socket: "/tmp/sdn-does-not-exist/notify.sock"}
	if err := n.Ready(); err == nil {
		t.Fatal("sending to a missing socket returned no error")
	}
}
