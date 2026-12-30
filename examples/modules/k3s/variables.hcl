# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "host" {
  description = "Machine to run the cluster on, with an amd64 processor."
  type        = host
}

variable "release" {
  description = "Release of k3s."
  type        = string
  default     = "v1.37.4+k3s1"
  validation {
    condition     = can(regex("^v[0-9]+[.][0-9]+[.][0-9]+(-rc[0-9]+)?[+]k3s[0-9]+$", var.release))
    error_message = "A release looks like v1.2.3+k3s1."
  }
}

variable "sha256" {
  description = "SHA-256 of the k3s file of this release, for amd64."
  type        = string
  default     = "ad6b0a993104a25431e33689048daa021c446e0dbe084da22ab3efe4cea65107"
}

variable "api_names" {
  description = "Other names and addresses of the API, for its certificate."
  type        = list(string)
  default     = []
  validation {
    condition     = alltrue([for name in var.api_names : can(regex("^[A-Za-z0-9]([A-Za-z0-9.:-]*[A-Za-z0-9])?$", name))])
    error_message = "This is not a list of names and addresses."
  }
}

variable "token" {
  description = "Secret that the servers of a cluster share, which makes it one of several servers. It is not changed afterwards."
  type        = string
  default     = null
  sensitive   = true
  validation {
    condition     = var.token == null ? true : can(regex("^(K10[0-9a-f]{64}::server:)?[A-Za-z0-9]{32,}$", var.token))
    error_message = "A token has at least 32 letters and digits."
  }
}

variable "join" {
  description = "Address of a server of the cluster to join, which needs the token. The first server has none."
  type        = string
  default     = null
  validation {
    condition     = var.join == null ? true : can(regex("^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$", var.join))
    error_message = "This is not the name or the IPv4 address of a server."
  }
}

variable "delete_data" {
  description = "Whether the removal of the cluster deletes its data too."
  type        = bool
  default     = false
}
