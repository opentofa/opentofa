# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# Debian on the disk of a machine that is started on the live system. The machine then
# restarts, and the other resources of its host are applied to Debian.

resource "disk" "system" {
  host      = var.host
  device    = var.device
  root_size = var.root_size
  erase     = var.erase
}

resource "system" "debian" {
  host            = var.host
  disk            = disk.system.device
  hostname        = var.hostname
  authorized_keys = var.authorized_keys
  restart_timeout = var.restart_timeout
}
