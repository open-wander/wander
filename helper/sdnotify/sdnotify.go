// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// Package sdnotify sends service state to systemd over the notification
// socket described in sd_notify(3), so that a unit with Type=notify or
// Type=notify-reload knows when the agent is ready, reloading or stopping.
package sdnotify

import (
	"fmt"
	"net"
	"os"
)

// EnvSocket is the environment variable systemd sets to the notification
// socket's path.
const EnvSocket = "NOTIFY_SOCKET"

// Notifier sends state changes to systemd. The zero value, and a Notifier
// made when NOTIFY_SOCKET is unset, sends nothing.
type Notifier struct {
	socket string
}

// FromEnv returns a Notifier for the socket in NOTIFY_SOCKET and removes the
// variable from the environment. Removing it stops tasks and plugins started
// by the agent from inheriting it and sending messages in the agent's name.
func FromEnv() *Notifier {
	socket := os.Getenv(EnvSocket)
	_ = os.Unsetenv(EnvSocket)
	return &Notifier{socket: socket}
}

// Enabled reports whether the Notifier has a socket to send to.
func (n *Notifier) Enabled() bool {
	return n != nil && n.socket != ""
}

// Ready tells systemd that start-up or a reload has finished.
func (n *Notifier) Ready() error {
	return n.send("READY=1")
}

// Reloading tells systemd that a configuration reload has started. Type=
// notify-reload units need MONOTONIC_USEC with it; it is left out where the
// platform has no CLOCK_MONOTONIC.
func (n *Notifier) Reloading() error {
	state := "RELOADING=1"
	if usec, ok := monotonicUsec(); ok {
		state += fmt.Sprintf("\nMONOTONIC_USEC=%d", usec)
	}
	return n.send(state)
}

// Stopping tells systemd that the agent is shutting down.
func (n *Notifier) Stopping() error {
	return n.send("STOPPING=1")
}

func (n *Notifier) send(state string) error {
	if !n.Enabled() {
		return nil
	}

	// A leading '@' names a Linux abstract socket; the net package maps it
	// to the leading NUL byte the kernel expects.
	addr := &net.UnixAddr{Name: n.socket, Net: "unixgram"}
	conn, err := net.DialUnix("unixgram", nil, addr)
	if err != nil {
		return fmt.Errorf("connecting to systemd notification socket: %w", err)
	}
	defer conn.Close()

	if _, err := conn.Write([]byte(state)); err != nil {
		return fmt.Errorf("sending %q to systemd: %w", state, err)
	}
	return nil
}
