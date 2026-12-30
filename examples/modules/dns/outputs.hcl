# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

output "unit" {
  description = "Unit of systemd that runs the server."
  value       = service.dns.name
}
