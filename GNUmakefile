SHELL = bash
PROJECT_ROOT := $(patsubst %/,%,$(dir $(abspath $(lastword $(MAKEFILE_LIST)))))
THIS_OS := $(shell uname | cut -d- -f1)
THIS_ARCH := $(shell uname -m)

GO_MODULE = github.com/open-wander/wander

# Development tools are pinned with tool directives and run with go tool, so a
# checkout always runs the versions it pins. templ is a tool of the main module,
# which already depends on it. The rest share tools/go.mod, except buf,
# codecgen, golangci-lint and protoc-gen-go: each needs dependency versions the
# others do not allow, so each has its own module under tools/.
TOOL = go tool -modfile=$(PROJECT_ROOT)/tools/go.mod
BUF = go tool -modfile=$(PROJECT_ROOT)/tools/buf/go.mod buf
GOLANGCI_LINT = go tool -modfile=$(PROJECT_ROOT)/tools/golangci-lint/go.mod golangci-lint
PROTOC_GEN_GO_BIN = go tool -modfile=$(PROJECT_ROOT)/tools/protoc-gen-go/go.mod -n protoc-gen-go
TOOL_MODULES = tools tools/buf tools/codecgen tools/golangci-lint tools/protoc-gen-go

empty :=
space := $(empty) $(empty)
comma := ,

GIT_COMMIT := $(shell git rev-parse HEAD)
GIT_DIRTY := $(if $(shell git status --porcelain),+CHANGES)
GIT_COMMIT_FLAG = $(GO_MODULE)/version.GitCommit=$(GIT_COMMIT)$(GIT_DIRTY)

# build date is based on most recent commit, in RFC3339 format
BUILD_DATE ?= $(shell TZ=UTC0 git show -s --format=%cd --date=format-local:'%Y-%m-%dT%H:%M:%SZ' HEAD)
BUILD_DATE_FLAG = $(GO_MODULE)/version.BuildDate=$(BUILD_DATE)

GO_LDFLAGS = -X $(GIT_COMMIT_FLAG) -X $(BUILD_DATE_FLAG)

GOPATH := $(shell go env GOPATH)

# Respect $GOBIN if set in environment or via $GOENV file.
BIN := $(shell go env GOBIN)
ifndef BIN
BIN := $(GOPATH)/bin
endif

GO_TAGS := $(GO_TAGS)

ifeq ($(CI),true)
GO_TAGS := codegen_generated $(GO_TAGS)
endif

# Don't embed the Wander UI when the WANDER_NO_UI env var is set.
ifndef WANDER_NO_UI
GO_TAGS := ui $(GO_TAGS)
endif

#GOTEST_GROUP is set in CI pipelines. We have to set it for local run.
ifndef GOTEST_GROUP
GOTEST_GROUP := nomad client command drivers quick
endif

# Wander's first published release is the protobuf compatibility baseline for
# subsequent development. The immutable fork-point tag remains the 1.6.5
# provenance boundary, but new protocol changes compare against Wander 0.1.0.
PROTO_COMPARE_TAG ?= v0.1.0

# LAST_RELEASE is the git sha of the latest release corresponding to this branch. main should have the latest
# published release, and release branches should point to the latest published release in the X.Y release line.
LAST_RELEASE ?= wander-v0.3.2

default: help

ifeq (Linux,$(THIS_OS))
ALL_TARGETS = linux_386 \
	linux_amd64 \
	linux_arm \
	linux_arm64 \
	windows_386 \
	windows_amd64
endif

ifeq (s390x,$(THIS_ARCH))
ALL_TARGETS = linux_s390x
endif

ifeq (Darwin,$(THIS_OS))
ALL_TARGETS = darwin_amd64 \
	darwin_arm64
endif

ifeq (FreeBSD,$(THIS_OS))
ALL_TARGETS = freebsd_amd64
endif

# Allow overriding ALL_TARGETS via $TARGETS
ifdef TARGETS
ALL_TARGETS = $(TARGETS)
endif

SUPPORTED_OSES = Darwin Linux FreeBSD Windows MSYS_NT

CGO_ENABLED = 1

# include per-user customization after all variables are defined
-include GNUMakefile.local

pkg/%/wander: GO_OUT ?= $@
pkg/%/wander: CC ?= $(shell go env CC)
pkg/%/wander: ## Build Wander for GOOS_GOARCH, e.g. pkg/linux_amd64/wander
ifeq (,$(findstring $(THIS_OS),$(SUPPORTED_OSES)))
	$(warning WARNING: Building Wander is only supported on $(SUPPORTED_OSES); not $(THIS_OS))
endif
	@echo "==> Building $@ with tags $(GO_TAGS)..."
	@CGO_ENABLED=$(CGO_ENABLED) \
		GOOS=$(firstword $(subst _, ,$*)) \
		GOARCH=$(lastword $(subst _, ,$*)) \
		CC=$(CC) \
		go build -trimpath -ldflags "$(GO_LDFLAGS)" -tags "$(GO_TAGS)" -o $(GO_OUT)

ifneq (armv7l,$(THIS_ARCH))
pkg/linux_arm/wander pkg/linux_arm/.release-notices/THIRD_PARTY_NOTICES.md: CC = arm-linux-gnueabihf-gcc
endif

ifneq (aarch64,$(THIS_ARCH))
pkg/linux_arm64/wander pkg/linux_arm64/.release-notices/THIRD_PARTY_NOTICES.md: CC = aarch64-linux-gnu-gcc
endif

ifeq (Darwin,$(THIS_OS))
pkg/linux_%/wander: CGO_ENABLED = 0
endif

pkg/windows_%/wander: GO_OUT = $@.exe
pkg/windows_%/wander: GO_TAGS += timetzdata

# Define package targets for each of the build targets we actually have on this system
define makePackageTarget

pkg/$(1)/.release-notices/THIRD_PARTY_NOTICES.md: ci/prepare-release-notices.sh docs/licenses/RELEASE-NOTICES.md LICENSE $(wildcard docs/licenses/third-party/*.txt)
	@echo "==> Preparing release notices for $(1)..."
	@GOOS=$(firstword $(subst _, ,$(1))) \
		GOARCH=$(lastword $(subst _, ,$(1))) \
		CGO_ENABLED=$(CGO_ENABLED) \
		CC=$$(CC) \
		GOFLAGS="-tags=$(subst $(space),$(comma),$(strip $(GO_TAGS)))" \
		./ci/prepare-release-notices.sh pkg/$(1)

pkg/$(1).zip: pkg/$(1)/wander pkg/$(1)/.release-notices/THIRD_PARTY_NOTICES.md
	@echo "==> Packaging for $(1)..."
	@rm -f pkg/$(1).zip
	@cd pkg/$(1) && zip -q ../$(1).zip wander*
	@cd pkg/$(1)/.release-notices && zip -qr ../../$(1).zip LICENSE.txt THIRD_PARTY_NOTICES.md licenses

endef

# Reify the package targets
$(foreach t,$(ALL_TARGETS),$(eval $(call makePackageTarget,$(t))))

.PHONY: bootstrap
bootstrap: deps git-hooks # Install all dependencies

.PHONY: deps
deps: ## Download the pinned development tools
	@echo "==> Downloading development tools..."
	go mod download
	@for mod in $(TOOL_MODULES); do (cd $$mod && go mod download) || exit 1; done

.PHONY: templ-deps
templ-deps: ## Kept for external callers; templ now runs with go tool
	go mod download github.com/a-h/templ

.PHONY: git-hooks
git-dir = $(shell git rev-parse --git-dir)
git-hooks: $(git-dir)/hooks/pre-push
$(git-dir)/hooks/%: dev/hooks/%
	cp $^ $@
	chmod 755 $@

.PHONY: check
check: ## Lint the source code
	@echo "==> Linting source code..."
	@$(GOLANGCI_LINT) run

	@echo "==> Linting hclog statements..."
	@$(TOOL) hclogvet .

	@echo "==> Checking for breaking changes in protos..."
	@$(BUF) breaking --config tools/buf/buf.yaml --against-config tools/buf/buf.yaml --against .git#tag=$(PROTO_COMPARE_TAG)

	@echo "==> Check proto files are in-sync..."
	@$(MAKE) proto
	@if (git status -s | grep -q .pb.go); then echo the following proto files are out of sync; git status -s | grep .pb.go; exit 1; fi

	@echo "==> Check format of jobspecs and HCL files..."
	@$(MAKE) hclfmt
	@if (git status -s | grep -q -e '\.hcl$$' -e '\.nomad$$' -e '\.tf$$'); then echo the following HCL files are out of sync; git status -s | grep -e '\.hcl$$' -e '\.nomad$$' -e '\.tf$$'; exit 1; fi

	@echo "==> Check API package is isolated from rest"
	@cd ./api && if go list --test -f '{{ join .Deps "\n" }}' . | grep github.com/open-wander/wander/ | grep -v -e /wander/api/ -e wander/api.test; then echo "  /api package depends the ^^ above internal wander packages.  Remove such dependency"; exit 1; fi

	@echo "==> Check command package does not import structs"
	@cd ./command && if go list -f '{{ join .Imports "\n" }}' . | grep github.com/open-wander/wander/nomad/structs; then echo "  /command package imports the structs pkg. Remove such import"; exit 1; fi

	@echo "==> Checking Go mod.."
	@GO111MODULE=on $(MAKE) tidy
	@if (git status --porcelain | grep -Eq "go\.(mod|sum)"); then \
		echo go.mod or go.sum needs updating; \
		git --no-pager diff go.mod; \
		git --no-pager diff go.sum; \
		exit 1; fi

	@echo "==> Check raft util msg type mapping are in-sync..."
	@go generate ./helper/raftutil/
	@if (git status -s ./helper/raftutil| grep -q .go); then echo "raftutil helper message type mapping is out of sync. Run go generate ./... and push."; exit 1; fi

.PHONY: checkscripts
checkscripts: ## Lint shell scripts
	@echo "==> Linting scripts..."
	@find scripts -type f -name '*.sh' | xargs shellcheck

.PHONY: checkproto
checkproto: ## Lint protobuf files
	@echo "==> Lint proto files..."
	@$(BUF) lint --config tools/buf/buf.yaml

	@echo "==> Checking for breaking changes in protos..."
	@$(BUF) breaking --config tools/buf/buf.yaml --against-config tools/buf/buf.yaml --against .git#tag=$(PROTO_COMPARE_TAG)

.PHONY: all-tools
all-tools: ## Run every code generator, then every lint and sync check
	@$(MAKE) generate-all
	@$(MAKE) check

.PHONY: generate-all
generate-all: templ-generate generate-structs proto ## Generate templates, structs, and protobufs

.PHONY: generate-structs
generate-structs: LOCAL_PACKAGES = $(shell go list ./...)
generate-structs: ## Update generated code
	@echo "==> Running go generate..."
	@go generate $(LOCAL_PACKAGES)

.PHONY: proto
proto: ## Generate protobuf bindings
	@echo "==> Generating proto bindings..."
	@PATH="$$(dirname "$$($(PROTOC_GEN_GO_BIN))"):$$PATH" $(BUF) --config tools/buf/buf.yaml --template tools/buf/buf.gen.yaml generate

changelog: ## Generate changelog from entries
	@$(TOOL) changelog-build -last-release $(LAST_RELEASE) -this-release HEAD \
		-entries-dir .changelog/ -changelog-template ./.changelog/changelog.tmpl -note-template ./.changelog/note.tmpl

## We skip the terraform directory as there are templated hcl configurations
## that do not successfully compile without rendering
.PHONY: hclfmt
hclfmt: ## Format HCL files with hclfmt
	@echo "==> Formatting HCL"
	@find . -name '.terraform' -prune \
	        -o -name 'upstart.nomad' -prune \
	        -o -name '.git' -prune \
	        -o -name 'node_modules' -prune \
	        -o -name '.next' -prune \
	        -o -path './command/testdata' -prune \
	        -o \( -name '*.nomad' -o -name '*.hcl' -o -name '*.tf' \) \
	      -print0 | xargs -0 $(TOOL) hclfmt -w

.PHONY: tidy
tidy: ## Tidy up the go mod files
	@echo "==> Tidy up submodules"
	@for mod in $(TOOL_MODULES); do (cd $$mod && go mod tidy) || exit 1; done
	@cd api && go mod tidy
	@cd admission && go mod tidy
	@cd integration && go mod tidy
	@echo "==> Tidy wander module"
	@go mod tidy

.PHONY: dev
dev: GOOS=$(shell go env GOOS)
dev: GOARCH=$(shell go env GOARCH)
dev: DEV_TARGET=pkg/$(GOOS)_$(GOARCH)/wander
dev: hclfmt ## Build for the current development platform
	@echo "==> Removing old development build..."
	@rm -f $(PROJECT_ROOT)/$(DEV_TARGET)
	@rm -f $(PROJECT_ROOT)/bin/wander
	@rm -f $(BIN)/wander
	@if [ -d vendor ]; then echo -e "==> WARNING: Found vendor directory.  This may cause build errors, consider running 'rm -r vendor' or 'make clean' to remove.\n"; fi
	@$(MAKE) --no-print-directory \
		$(DEV_TARGET) \
		GO_TAGS="$(GO_TAGS) $(WANDER_UI_TAG)"
	@mkdir -p $(PROJECT_ROOT)/bin
	@mkdir -p $(BIN)
	@cp $(PROJECT_ROOT)/$(DEV_TARGET) $(PROJECT_ROOT)/bin/
	@cp $(PROJECT_ROOT)/$(DEV_TARGET) $(BIN)

.PHONY: prerelease
prerelease: GO_TAGS=ui codegen_generated release
# Compatibility-sensitive codec outputs are reviewed, version-controlled
# source. Do not regenerate them as a side effect of packaging: their legacy
# generators are not compatible with the supported Go toolchain.
prerelease: ui-generate release ## Generate UI assets and build release packages

.PHONY: release
release: GO_TAGS=ui codegen_generated release
release: clean $(foreach t,$(ALL_TARGETS),pkg/$(t).zip) ## Build all release packages which can be built on this platform.
	@echo "==> Results:"
	@$(TOOL) tree --dirsfirst $(PROJECT_ROOT)/pkg

MACOS_SIGN_IDENTITY ?= Developer ID Application: Lance Norman Haig (VC27MNBWFP)
MACOS_NOTARY_PROFILE ?= VC27MNBWFP-notary

# Signs and notarises the macOS archives of the draft release VERSION and then
# publishes it. Runs on the Mac that holds the Developer ID identity and the
# notarytool Keychain profile; see docs/operations/releasing.md.
.PHONY: release-darwin
release-darwin: ## Sign the macOS archives of a draft release and publish it (VERSION=x.y.z)
	@test -n "$(VERSION)" || { echo "usage: make release-darwin VERSION=x.y.z" >&2; exit 1; }
	@MACOS_SIGN_IDENTITY="$(MACOS_SIGN_IDENTITY)" \
		MACOS_NOTARY_PROFILE="$(MACOS_NOTARY_PROFILE)" \
		bash ci/release-darwin.sh "$(VERSION)"

.PHONY: test-wander
test-wander: GOTEST_PKGS=$(foreach g,$(GOTEST_GROUP),$(shell go run -modfile=tools/go.mod tools/missing/main.go ci/test-core.json $(g)))
test-wander: # dev ## Run Wander unit tests
	@echo "==> Running Wander unit tests $(GOTEST_GROUP)"
	@echo "==> with packages $(GOTEST_PKGS)"
	$(TOOL) gotestsum --format=testname --rerun-fails=3 --packages="$(GOTEST_PKGS)" -- \
		-cover \
		-p=1 \
		-timeout=20m \
		-count=1 \
		-tags "$(GO_TAGS)" \
		$(GOTEST_PKGS)

.PHONY: test-wander-module
test-wander-module: dev ## Run Wander unit tests on sub-module
	@echo "==> Running Wander unit tests on sub-module $(GOTEST_MOD)"
	cd $(GOTEST_MOD); $(TOOL) gotestsum --format=testname --rerun-fails=3 --packages=./... -- \
		-cover \
		-p=1 \
		-timeout=20m \
		-count=1 \
		-race \
		-tags "$(GO_TAGS)" \
		./...

.PHONY: e2e-test
e2e-test: dev ## Run the Wander e2e test suite
	@echo "==> Running Wander E2E test suites:"
	go test \
		$(if $(ENABLE_RACE),-race) $(if $(VERBOSE),-v) \
		-timeout=900s \
		-tags "$(GO_TAGS)" \
		github.com/open-wander/wander/e2e

.PHONY: integration-test
integration-test: dev ## Run Wander integration tests
	@echo "==> Running Wander integration test suites:"
	WANDER_E2E_VAULTCOMPAT=1 go test \
		-v \
		-race \
		-timeout=900s \
		-count=1 \
		-tags "$(GO_TAGS)" \
		github.com/open-wander/wander/e2e/vaultcompat

.PHONY: integration-cluster-test
integration-cluster-test: INTEGRATION_ARCH ?= $(shell go env GOARCH)
integration-cluster-test: templ-generate ## Run the multi-node cluster tests in integration/ (requires Docker)
	@$(MAKE) -B pkg/linux_$(INTEGRATION_ARCH)/wander GO_TAGS=release CGO_ENABLED=1 \
		GO_OUT=$(PROJECT_ROOT)/pkg/integration/wander
	@echo "==> Running Wander integration cluster tests..."
	@cd integration && go test -tags integration -count=1 -v -timeout=35m ./...

# Starts the cluster on the published UPGRADE_FROM binary, checked against the
# sums pinned in integration/upgrade, and upgrades it to this checkout's build.
# 0.1.1 is the oldest release an upgrade is tested from; the other releases run
# the test that also changes state while the servers are on mixed versions.
.PHONY: integration-upgrade-test
integration-upgrade-test: INTEGRATION_ARCH ?= $(shell go env GOARCH)
integration-upgrade-test: UPGRADE_FROM ?= 0.1.1
integration-upgrade-test: UPGRADE_TEST = $(if $(filter 0.1.1,$(UPGRADE_FROM)),TestUpgrade_Rolling,TestUpgrade_MixedVersions)
integration-upgrade-test: templ-generate ## Run a rolling upgrade test from UPGRADE_FROM in integration/ (requires Docker, network)
	@$(MAKE) -B pkg/linux_$(INTEGRATION_ARCH)/wander GO_TAGS=release CGO_ENABLED=1 \
		GO_OUT=$(PROJECT_ROOT)/pkg/integration/wander
	@echo "==> Fetching Wander $(UPGRADE_FROM) (linux/$(INTEGRATION_ARCH))..."
	@bash integration/upgrade/fetch-release.sh $(INTEGRATION_ARCH) $(UPGRADE_FROM) $(PROJECT_ROOT)/pkg/integration/wander-$(UPGRADE_FROM)
	@echo "==> Running Wander rolling upgrade test..."
	@cd integration && UPGRADE_FROM=$(UPGRADE_FROM) go test -tags 'integration upgrade' -run '^$(UPGRADE_TEST)$$' -count=1 -v -timeout=40m ./...

.PHONY: clean
clean: GOPATH=$(shell go env GOPATH)
clean: ## Remove build artifacts
	@echo "==> Cleaning build artifacts..."
	@rm -rf "$(PROJECT_ROOT)/bin/"
	@rm -rf "$(PROJECT_ROOT)/pkg/"
	@rm -rf "$(PROJECT_ROOT)/vendor/"
	@rm -f "$(BIN)/wander"

.PHONY: testcluster
testcluster: ## Bring up a Linux test cluster using Vagrant. Set PROVIDER if necessary.
	vagrant up wander-server01 \
		wander-server02 \
		wander-server03 \
		wander-client01 \
		wander-client02 \
		wander-client03 \
		$(if $(PROVIDER),--provider $(PROVIDER))

.PHONY: dev-ui
dev-ui: ## Build a dev UI binary (uses HTMX UI)
	@$(MAKE) WANDER_UI_TAG="ui" dev ## Build a dev binary with the UI baked in

HELP_FORMAT="    \033[36m%-25s\033[0m %s\n"
.PHONY: help
help: ## Display this usage information
	@echo "Valid targets:"
	@grep -E '^[^ ]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		sort | \
		awk 'BEGIN {FS = ":.*?## "}; \
			{printf $(HELP_FORMAT), $$1, $$2}'
	@echo ""
	@echo "This host will build the following targets if 'make release' is invoked:"
	@echo $(ALL_TARGETS) | sed 's/^/    /'

.PHONY: ui-generate
ui-generate: ## Generate Go code from templ templates
	@echo "==> Generating templ templates..."
	@cd ui && go tool templ generate

.PHONY: site-generate
site-generate: ## Generate Go code from website templ templates
	@echo "==> Generating website templ templates..."
	@$(MAKE) -C site generate

.PHONY: templ-generate
templ-generate: ui-generate site-generate ## Generate all Go code from templ templates

.PHONY: ui-watch
ui-watch: ## Watch and regenerate templ templates on changes
	@echo "==> Watching templ templates for changes..."
	@cd ui && go tool templ generate --watch

.PHONY: ui-fmt
ui-fmt: ## Format templ template files
	@echo "==> Formatting templ templates..."
	@cd ui && go tool templ fmt .

.PHONY: ui-css
ui-css: ## Build Tailwind CSS for production (minified)
	@echo "==> Building production CSS..."
	@cd ui && $(MAKE) build-css

.PHONY: ui-css-dev
ui-css-dev: ## Build Tailwind CSS for development (not minified)
	@echo "==> Building development CSS..."
	@cd ui && $(MAKE) build-css-dev

.PHONY: ui-css-watch
ui-css-watch: ## Watch and rebuild Tailwind CSS on changes
	@echo "==> Watching CSS files for changes..."
	@cd ui && $(MAKE) watch-css

.PHONY: ui-setup
ui-setup: ## Setup UI dependencies (Tailwind CLI + npm packages)
	@echo "==> Setting up UI dependencies..."
	@cd ui && $(MAKE) setup

.PHONY: site-build
site-build: ## Build the static Wander website
	@$(MAKE) -C site build

.PHONY: site-check
site-check: ## Build and test the static Wander website
	@$(MAKE) -C site check

.PHONY: ui-dev
ui-dev: ## Run UI development server with hot-reload (air)
	@echo "==> Starting UI development server with hot-reload..."
	@cd ui && air

.PHONY: version
version: ## Lookup the current build version
ifneq (,$(wildcard version/version_ent.go))
	@$(CURDIR)/scripts/version.sh version/version.go version/version_ent.go
else
	@$(CURDIR)/scripts/version.sh version/version.go version/version.go
endif

.PHONY: missing
missing: ## Check for packages not being tested
	@echo "==> Checking for packages not being tested ..."
	@go run -modfile tools/go.mod tools/missing/main.go ci/test-core.json

.PHONY: ec2info
ec2info: ## Generate AWS EC2 CPU specification table
	@echo "==> Generating AWS EC2 specifications ..."
	@go run -modfile tools/go.mod tools/ec2info/main.go

.PHONY: cl
cl: ## Create a new Changelog entry
	@go run -modfile tools/go.mod tools/cl-entry/main.go

.PHONY: test
test: GOTEST_PKGS := $(foreach g,$(GOTEST_GROUP),$(shell go run -modfile=tools/go.mod tools/missing/main.go ci/test-core.json $(g)))
test: ## Use this target as a smoke test
	@echo "==> Running Wander smoke tests on groups: $(GOTEST_GROUP)"
	@echo "==> with packages: $(GOTEST_PKGS)"
	$(TOOL) gotestsum --format=testname --packages="$(GOTEST_PKGS)" -- \
		-cover \
		-p=1 \
		-timeout=20m \
		-count=1 \
		-tags "$(GO_TAGS)" \
		$(GOTEST_PKGS)
