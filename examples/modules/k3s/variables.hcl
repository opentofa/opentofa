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

variable "delete_data" {
  description = "Whether the removal of the cluster deletes its data too."
  type        = bool
  default     = false
}
