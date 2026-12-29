# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# Settings of the SSH server. When they fail or prevent a new connection, the
# machine puts the previous ones back by itself.

locals {
  settings = { for name, value in var.settings : name => lookup({ "true" = "yes", "false" = "no" }, value, value) }
}

resource "file" "settings" {
  host       = var.host
  path       = "/etc/ssh/sshd_config.d/${var.name}.conf"
  content    = templatefile("sshd.conf.tpl", { settings = local.settings })
  owner      = "root"
  group      = "root"
  validate   = "/usr/sbin/sshd -t -f %s"
  privileged = true
}

# The reload checks the whole configuration. sshd -T then tells what it gives,
# with one line for each value of some keywords: another file may have set one
# first. The file is absent when the first change is undone, or after a removal.
action "command" "reload" {
  host         = var.host
  command      = <<-EOT
    systemctl try-reload-or-restart '${var.service}' || exit
    test -e '${file.settings.path}' || exit 0
    /usr/sbin/sshd -T | awk '
      { key = tolower($1); $1 = ""; value = tolower($0); sub(/without-password/, "prohibit-password", value) }
      running { found[key] = found[key] value; next }
      { wanted[key] = wanted[key] value }
      END {
        for (key in wanted) if (found[key] != wanted[key]) { print "sshd uses " key found[key] ", not" wanted[key]; failed = 1 }
        exit failed
      }
    ' '${file.settings.path}' running=1 - >&2
  EOT
  privileged   = true
  rollback     = var.rollback
  triggered_by = [file.settings]
  on_delete    = true
}
