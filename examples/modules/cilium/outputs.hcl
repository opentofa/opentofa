# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

output "release" {
  description = "Release that a cluster without Cilium gets."
  value       = var.release
}
