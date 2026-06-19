.DEFAULT_GOAL := help

GOLANGCI_LINT_VERSION := v2.12.2
GOVULNCHECK_VERSION := v1.4.0
GOFUMPT_VERSION := v0.7.0
COVER_THRESHOLD := 90
BENCH ?= .
BENCH_COUNT ?= 1
BENCH_TIME ?=
BENCH_PKG ?= ./...
CPU_PROFILE ?=
MEM_PROFILE ?=

BENCH_FLAGS := -run '^$$' -bench=$(BENCH) -benchmem -count=$(BENCH_COUNT)
ifneq ($(BENCH_TIME),)
BENCH_FLAGS += -benchtime=$(BENCH_TIME)
endif
ifneq ($(CPU_PROFILE),)
BENCH_FLAGS += -cpuprofile=$(CPU_PROFILE)
endif
ifneq ($(MEM_PROFILE),)
BENCH_FLAGS += -memprofile=$(MEM_PROFILE)
endif

.PHONY: help fmt fmt-check lint vet build test cover fuzz bench tidy vuln apidiff diff ci

help: ## List available targets.
	@awk 'BEGIN {FS = ":.*## "}; /^[a-zA-Z_-]+:.*## / {printf "%-14s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

fmt: ## Format Go files.
	gofmt -s -w $$(find . -name '*.go' -not -path './tools/jsref/*')

fmt-check: ## Fail if Go files are not formatted.
	@test -z "$$(gofmt -s -l $$(find . -name '*.go' -not -path './tools/jsref/*'))"

lint: ## Run golangci-lint.
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run ./...

vet: ## Run go vet.
	go vet ./...

build: ## Build all packages.
	go build ./...

test: ## Run race-enabled tests.
	go test -race ./...

cover: ## Run coverage and enforce the configured threshold.
	@go test -coverprofile=coverage.out ./...
	@go tool cover -func=coverage.out | awk -v threshold=$(COVER_THRESHOLD) '/^total:/ {gsub("%","",$$3); if ($$3+0 < threshold) {printf "coverage %.1f%% below %.1f%%\n", $$3, threshold; exit 1}}'

fuzz: ## Run fuzz targets for a bounded duration.
	go test -run '^$$' -fuzz=FuzzParseCacheControl -fuzztime=10s ./...
	go test -run '^$$' -fuzz=FuzzVaryMatching -fuzztime=10s ./...
	go test -run '^$$' -fuzz=FuzzPolicyUnmarshalJSON -fuzztime=10s ./...
	go test -run '^$$' -fuzz=FuzzHTTPDateParsingThroughPolicy -fuzztime=10s ./...

bench: ## Run benchmarks. Optional: BENCH=Name BENCH_COUNT=5 CPU_PROFILE=cpu.out MEM_PROFILE=mem.out.
	go test $(BENCH_FLAGS) $(BENCH_PKG)
ifneq ($(CPU_PROFILE),)
	go tool pprof -top $(CPU_PROFILE)
endif
ifneq ($(MEM_PROFILE),)
	go tool pprof -top -alloc_space $(MEM_PROFILE)
endif

tidy: ## Tidy and verify modules.
	go mod tidy
	go mod verify
	git diff --exit-code -- go.mod go.sum

vuln: ## Run govulncheck.
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

apidiff: ## Placeholder for public API compatibility checks before release.
	@echo "apidiff requires a release baseline; skipping for initial v0 work"

diff: ## Run the differential fixture harness.
	go test -tags differential -run TestDifferentialFixtures ./...

ci: fmt-check lint vet build test cover vuln diff ## Run the local CI pipeline.
