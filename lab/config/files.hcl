# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

# Exists on a new machine: the first plan shows what it overwrites.
resource "file" "motd" {
  host       = host.node["node1"]
  path       = "/etc/motd"
  content    = "Managed by tofa (${var.environment}).\n"
  privileged = true
}

resource "file" "settings" {
  host       = host.node["node1"]
  path       = local.settings
  mode       = "0600"
  privileged = true
  content    = <<-EOT
    environment = ${var.environment}
    workers = 2
  EOT
}

# Refers to the settings: it is created after them.
resource "file" "profile" {
  host       = host.node["node1"]
  path       = "/etc/profile.d/tofa-lab.sh"
  content    = "export TOFA_LAB_SETTINGS=${file.settings.path}\n"
  privileged = true
}

# In the home directory of the user: it needs no right of root.
resource "file" "note" {
  host    = host.node["node2"]
  path    = "/home/lab/tofa.txt"
  content = "Written without root (${var.environment}).\n"
}
