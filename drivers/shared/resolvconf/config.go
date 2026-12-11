// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

package resolvconf

import (
	"bufio"
	"bytes"
	"fmt"
	"net/netip"
	"os"
	"strings"
)

const (
	hostPath     = "/etc/resolv.conf"
	resolvedPath = "/run/systemd/resolve/resolv.conf"
	resolvedStub = "127.0.0.53"
)

// Config contains the parts of resolv.conf used by task DNS configuration.
type Config struct {
	Nameservers []string
	Searches    []string
	Options     []string
}

// SystemPath returns the host resolver configuration to copy into tasks. When
// systemd-resolved manages the host, /etc/resolv.conf names only its stub
// listener, which a task in its own network namespace cannot reach, so the
// file that lists the upstream servers is used instead.
func SystemPath() string {
	return systemPath(hostPath, resolvedPath)
}

func systemPath(host, resolved string) string {
	config, err := Read(host)
	if err == nil && len(config.Nameservers) == 1 && config.Nameservers[0] == resolvedStub {
		return resolved
	}
	return host
}

// Read parses a resolver configuration file.
func Read(path string) (Config, error) {
	content, err := os.ReadFile(path) // #nosec G304 -- path is a resolver file chosen by the agent or test, not request input
	if err != nil {
		return Config{}, err
	}
	return Parse(content), nil
}

// Parse extracts nameserver, search, and options directives. For search and
// options, the last directive wins, matching resolv.conf semantics.
func Parse(content []byte) Config {
	var config Config
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for scanner.Scan() {
		line := scanner.Text()
		if comment := strings.IndexAny(line, "#;"); comment >= 0 {
			line = line[:comment]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}

		switch fields[0] {
		case "nameserver":
			if _, err := netip.ParseAddr(fields[1]); err == nil {
				config.Nameservers = append(config.Nameservers, fields[1])
			}
		case "search":
			config.Searches = append(config.Searches[:0], fields[1:]...)
		case "domain":
			config.Searches = append(config.Searches[:0], fields[1])
		case "options":
			config.Options = append(config.Options[:0], fields[1:]...)
		}
	}
	return config
}

// Write creates a resolver configuration suitable for bind-mounting into a task.
func Write(path string, nameservers, searches, options []string) error {
	var content strings.Builder
	for _, nameserver := range nameservers {
		if _, err := netip.ParseAddr(nameserver); err != nil {
			return fmt.Errorf("bad nameserver address %q: %w", nameserver, err)
		}
		fmt.Fprintf(&content, "nameserver %s\n", nameserver)
	}
	writeResolverDirective(&content, "search", searches)
	writeResolverDirective(&content, "options", options)
	return os.WriteFile(path, []byte(content.String()), 0o644) // #nosec G306 -- the file is bind-mounted into tasks that run as other users, which must be able to read it
}

func writeResolverDirective(content *strings.Builder, name string, values []string) {
	if len(values) > 0 {
		fmt.Fprintf(content, "%s %s\n", name, strings.Join(values, " "))
	}
}
