# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

# A Kubernetes cluster of three servers, which are only reached through the
# bastion: the SSH configuration of the lab tells it.

variable "token" {
  description = "Secret that the servers share."
  type        = string
  sensitive   = true
}

host "server" {
  for_each = {
    server1 = "10.36.10.21"
    server2 = "10.36.10.22"
    server3 = "10.36.10.23"
  }
  address = each.value
}

# Each server comes after the former one: they join, and later restart, one by
# one, so that the majority of them always runs.
module "server1" {
  source = "../../examples/modules/k3s"
  host   = host.server["server1"]
  token  = var.token
}

module "server2" {
  source     = "../../examples/modules/k3s"
  host       = host.server["server2"]
  token      = var.token
  join       = host.server["server1"].address
  depends_on = [module.server1]
}

module "server3" {
  source     = "../../examples/modules/k3s"
  host       = host.server["server3"]
  token      = var.token
  join       = host.server["server1"].address
  depends_on = [module.server2]
}

module "cilium" {
  source     = "../../examples/modules/cilium"
  host       = host.server["server1"]
  kubectl    = module.server1.kubectl
  kubeconfig = module.server1.kubeconfig
  depends_on = [module.server3]
}
