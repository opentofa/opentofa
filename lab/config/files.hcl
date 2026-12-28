# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

# Exists on a new machine: the first plan shows what it overwrites.
resource "file" "motd" {
  host    = host.node
  path    = "/etc/motd"
  content = "Managed by tofa (${var.environment}).\n"
}

resource "file" "settings" {
  host    = host.node
  path    = local.settings
  mode    = "0600"
  content = <<-EOT
    environment = ${var.environment}
    workers = 2
  EOT
}

# Refers to the settings: it is created after them.
resource "file" "profile" {
  host    = host.node
  path    = "/etc/profile.d/tofa-lab.sh"
  content = "export TOFA_LAB_SETTINGS=${file.settings.path}\n"
}
