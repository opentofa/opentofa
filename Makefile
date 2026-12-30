# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

GO ?= go
# Tools installed by make prepare, used before those of the system.
BIN := $(CURDIR)/.bin
export PATH := $(BIN):$(PATH)
# Each development tool is pinned in its own module under tools/.
GOLANGCI_LINT = $(GO) tool -modfile=$(CURDIR)/tools/golangci-lint/go.mod golangci-lint
BUF = $(GO) tool -modfile=tools/buf/go.mod buf
GORELEASER = $(GO) tool -modfile=tools/goreleaser/go.mod goreleaser
# This one is written here: it is tested and checked like the command.
LICENSES := tools/licenses
# Where the command embeds the agents from.
AGENTS := internal/transport/agents

.PHONY: help prepare agents build licenses man completions generate test format format-check lint snapshot lab-up lab-down lab-status lab-plan lab-apply lab-remove lab-destroy
.DEFAULT_GOAL := help

help: ## Show the targets.
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  %-14s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

prepare: ## Install the pinned OpenTofu into .bin.
	scripts/prepare.sh $(BIN)

agents: ## Build the agents that the command embeds.
	@mkdir -p bin
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(GO) build -trimpath -buildvcs=false -ldflags '-s -w' \
			-o bin/tofa-agent_linux_$$arch ./cmd/tofa-agent && \
		gzip -9nc bin/tofa-agent_linux_$$arch >$(AGENTS)/tofa-agent_linux_$$arch.gz || exit 1; \
	done

build: agents ## Build the command into bin/tofa.
	$(GO) build -trimpath -o bin/tofa ./cmd/tofa

licenses: ## Build bin/licenses, which writes the licences of the code of others in a program.
	$(GO) -C $(LICENSES) build -trimpath -o $(CURDIR)/bin/licenses .

man: ## Write the manual pages into man/.
	$(GO) run ./internal/cli/man man

completions: ## Write the completion scripts of the shells into completions/.
	@mkdir -p completions
	$(GO) run ./cmd/tofa completion bash >completions/tofa.bash
	$(GO) run ./cmd/tofa completion zsh >completions/_tofa
	$(GO) run ./cmd/tofa completion fish >completions/tofa.fish

generate: ## Generate the code of the protocol of the providers.
	$(BUF) generate

test: ## Run the unit and functional tests.
	$(GO) test -race -count=1 ./...
	$(GO) -C $(LICENSES) test -race -count=1 ./...

format: ## Format the sources with gofmt and goimports.
	$(GOLANGCI_LINT) fmt
	cd $(LICENSES) && $(GOLANGCI_LINT) fmt

format-check: ## Check the formatting without modifying files.
	$(GOLANGCI_LINT) fmt --diff
	cd $(LICENSES) && $(GOLANGCI_LINT) fmt --diff

lint: ## Analyse the sources with golangci-lint and check that go.mod is tidy.
	$(GOLANGCI_LINT) run
	cd $(LICENSES) && $(GOLANGCI_LINT) run
	$(GO) mod tidy -diff
	$(GO) -C $(LICENSES) mod tidy -diff

snapshot: ## Build the release archives of every platform into dist/.
	$(GORELEASER) release --snapshot --clean

lab-up: prepare ## Create or start the libvirt lab and wait for its machines.
	lab/lab.sh up

lab-down: ## Stop the machines of the lab and keep their disks.
	lab/lab.sh down

lab-status: ## Show the machines of the lab, their address and SSH access.
	lab/lab.sh status

lab-plan: build ## Show what lab/config changes on the machines of the lab.
	lab/lab.sh plan

lab-apply: build ## Apply lab/config on the machines of the lab, without asking.
	lab/lab.sh apply

lab-remove: build ## Remove from the machines what lab/config manages, without asking.
	lab/lab.sh remove

lab-destroy: prepare ## Delete the machines of the lab, their disks and network.
	lab/lab.sh destroy
