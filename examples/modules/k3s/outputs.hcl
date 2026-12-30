# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

output "kubectl" {
  description = "Command that acts on the cluster, as root on the machine."
  value       = "${local.binary} kubectl"
}

output "kubeconfig" {
  description = "File of the machine with the credentials of the administrator."
  value       = "${directory.config.path}/k3s.yaml"
}
