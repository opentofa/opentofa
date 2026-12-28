# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

GO ?= go
# Each development tool is pinned in its own module under tools/.
GOLANGCI_LINT = $(GO) tool -modfile=tools/golangci-lint/go.mod golangci-lint
GORELEASER = $(GO) tool -modfile=tools/goreleaser/go.mod goreleaser

.PHONY: help build test format format-check lint snapshot
.DEFAULT_GOAL := help

help: ## Show the targets.
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  %-14s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build the command into bin/tofa.
	$(GO) build -trimpath -o bin/tofa ./cmd/tofa

test: ## Run the unit and functional tests.
	$(GO) test -race -count=1 ./...

format: ## Format the sources with gofmt and goimports.
	$(GOLANGCI_LINT) fmt

format-check: ## Check the formatting without modifying files.
	$(GOLANGCI_LINT) fmt --diff

lint: ## Analyse the sources with golangci-lint and check that go.mod is tidy.
	$(GOLANGCI_LINT) run
	$(GO) mod tidy -diff

snapshot: ## Build the release archives of every platform into dist/.
	$(GORELEASER) release --snapshot --clean
