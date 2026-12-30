# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "host" {
  description = "Machine whose kernel is configured."
  type        = host
}

variable "profiles" {
  description = "Named sets of parameters, the last one wins: security, network, memory, filesystem."
  type        = list(string)
  default     = []

  validation {
    condition     = alltrue([for name in var.profiles : contains(["security", "network", "memory", "filesystem"], name)])
    error_message = "The profiles are security, network, memory and filesystem."
  }
}

variable "parameters" {
  description = "Values by name of parameter, which win over the profiles."
  type        = map(string)
  default     = {}
}
