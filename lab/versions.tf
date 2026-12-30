# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

terraform {
  required_version = ">= 1.10"

  # The state lives outside the checkout, so that every worktree drives the
  # same lab: its path is given to init with -backend-config.
  backend "local" {}

  required_providers {
    libvirt = {
      source  = "dmacvicar/libvirt"
      version = "~> 0.9.9"
    }
  }
}

provider "libvirt" {
  uri = var.libvirt_uri
}
