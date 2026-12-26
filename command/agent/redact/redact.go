// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package redact removes credentials from agent configuration before it is
// logged or returned by the API. It keeps the rest, which operators need when
// they are working out why an agent behaves as it does.
package redact

import (
	"strings"

	"github.com/hashicorp/go-discover"
)

// Value is what stands in for a secret.
const Value = "<redacted>"

// secretJoinKeys are the parts of a go-discover option name that mark its value
// as a credential. Names such as tag_key do not match.
var secretJoinKeys = []string{"secret", "token", "password", "api_key", "access_key", "private_key"}

// JoinAddr hides the credentials in a join address given as a go-discover
// "provider=..." string. Plain addresses are returned unchanged.
func JoinAddr(addr string) string {
	if !strings.HasPrefix(addr, "provider=") {
		return addr
	}
	args, err := discover.Parse(addr)
	if err != nil {
		// Where the credentials are cannot be known.
		return "provider=" + Value
	}

	found := false
	for name := range args {
		lower := strings.ToLower(name)
		for _, part := range secretJoinKeys {
			if strings.Contains(lower, part) {
				args[name] = Value
				found = true
				break
			}
		}
	}
	if !found {
		return addr
	}
	return args.String()
}

// JoinAddrs applies JoinAddr to each address, leaving the given slice alone.
func JoinAddrs(addrs []string) []string {
	if addrs == nil {
		return nil
	}
	out := make([]string, len(addrs))
	for i, addr := range addrs {
		out[i] = JoinAddr(addr)
	}
	return out
}

// UserPassword hides the password of a "user:password" string. A string with no
// colon is hidden whole, because it may be a key used as the user name.
func UserPassword(auth string) string {
	if auth == "" {
		return ""
	}
	if user, _, ok := strings.Cut(auth, ":"); ok {
		return user + ":" + Value
	}
	return Value
}

// secretFlags are the agent's command line flags that carry a secret, with how
// each value is hidden.
var secretFlags = map[string]func(string) string{
	"vault-token":           whole,
	"consul-token":          whole,
	"consul-auth":           UserPassword,
	"acl-replication-token": whole,
	"encrypt":               whole,
	"join":                  JoinAddr,
	"retry-join":            JoinAddr,
}

func whole(string) string { return Value }

// Args returns a copy of a command line with the values of secret flags hidden,
// in both the "-flag=value" and "-flag value" forms.
func Args(args []string) []string {
	out := make([]string, len(args))
	var pending func(string) string
	for i, arg := range args {
		if pending != nil {
			out[i], pending = pending(arg), nil
			continue
		}
		out[i] = arg

		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-")
		name, value, inline := strings.Cut(name, "=")
		hide, ok := secretFlags[name]
		switch {
		case !ok:
		case inline:
			out[i] = arg[:len(arg)-len(value)] + hide(value)
		default:
			pending = hide
		}
	}
	return out
}
