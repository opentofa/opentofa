# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

output "url" {
  description = "Address of the site."
  value       = "http://${var.host.address == null ? "localhost" : var.host.address}:${var.port}/"
}
