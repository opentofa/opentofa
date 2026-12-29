# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

host "web" {
  address = "192.0.2.10"
}

variables {
  host     = host.web
  settings = { PasswordAuthentication = false, MaxAuthTries = 3, X11Forwarding = "no", PermitTunnel = true }
}

run "default" {
  assert {
    condition     = file.settings.content == "MaxAuthTries 3\nPasswordAuthentication no\nPermitTunnel yes\nX11Forwarding no\n"
    error_message = "The settings are not written as sshd reads them."
  }
  assert {
    condition     = output.path == "/etc/ssh/sshd_config.d/00-tofa.conf"
    error_message = "The file does not come before the other ones."
  }
}
