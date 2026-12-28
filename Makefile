# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

GO ?= go

.PHONY: help build test
.DEFAULT_GOAL := help

help: ## Show the targets.
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  %-14s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build the command into bin/tofa.
	$(GO) build -trimpath -o bin/tofa ./cmd/tofa

test: ## Run the unit and functional tests.
	$(GO) test -race -count=1 ./...
