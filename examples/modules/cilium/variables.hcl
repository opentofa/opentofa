# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "host" {
  description = "Machine of the cluster, with an amd64 processor."
  type        = host
}

variable "kubectl" {
  description = "Command that acts on the cluster, as root on the machine."
  type        = string
}

variable "kubeconfig" {
  description = "File of the machine with the credentials of the administrator."
  type        = string
}

variable "release" {
  description = "Release of Cilium to install."
  type        = string
  default     = "1.20.6"
  validation {
    condition     = can(regex("^[0-9]+[.][0-9]+[.][0-9]+(-[a-z0-9.]+)?$", var.release))
    error_message = "A release looks like 1.2.3."
  }
}

variable "sha256" {
  description = "SHA-256 of the chart of this release."
  type        = string
  default     = "f7039072dc5b78e038aa6327deb37f6e74f9a0a659b9a2113e9616aab750d46a"
}

# What upgrades Cilium later must have the same ones.
variable "values" {
  description = "Values of the chart. The default ones suit k3s on one node, without kube-proxy."
  type        = any
  default = {
    k8sServiceHost       = "127.0.0.1"
    k8sServicePort       = 6443
    kubeProxyReplacement = true
    ipam                 = { mode = "kubernetes" }
    operator             = { replicas = 1 }
  }
}

variable "gateway_api" {
  description = "Release of the Gateway API whose definitions are installed, and the SHA-256 of its standard-install.yaml."
  type        = object({ release = string, sha256 = string })
  default     = null
  validation {
    condition     = var.gateway_api == null ? true : can(regex("^v[0-9]+[.][0-9]+[.][0-9]+(-[a-z0-9.]+)?$", var.gateway_api.release))
    error_message = "A release of the Gateway API looks like v1.2.3."
  }
}

variable "helm" {
  description = "Release of Helm that installs the chart, and the SHA-256 of its archive for amd64."
  type        = object({ release = string, sha256 = string })
  default = {
    release = "v4.3.3"
    sha256  = "6cdf79e68da335e67f615c89c9ff090ff4733dbfef5ee8fd5f93ffbdd7460656"
  }
  validation {
    condition     = can(regex("^v[0-9]+[.][0-9]+[.][0-9]+(-[a-z0-9.]+)?$", var.helm.release))
    error_message = "A release of Helm looks like v1.2.3."
  }
}
