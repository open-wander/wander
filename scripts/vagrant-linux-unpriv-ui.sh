#!/usr/bin/env bash
# Copyright (c) HashiCorp, Inc.
# SPDX-License-Identifier: MPL-2.0

# templ needs no install: the ui make targets run the version pinned in go.mod
# with go tool.

# Install air for hot-reload development
go install github.com/air-verse/air@latest

# Setup UI dependencies (Tailwind CLI + npm packages for plugins)
cd /home/vagrant/wander/ui-htmx && make setup
