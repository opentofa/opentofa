# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "machines" {
  description = "Machines of the inventory. The id is the one that the inventory never changes; an address may have the length of its network."
  type = list(object({
    id       = string
    name     = string
    address  = optional(string)
    site     = optional(string)
    rack     = optional(string)
    role     = optional(string)
    tags     = optional(list(string), [])
    host_key = optional(string)
  }))

  validation {
    condition     = alltrue([for machine in var.machines : machine.id != null && machine.id != ""])
    error_message = "Each machine has an id."
  }
}

variable "minimum" {
  description = "Smallest number of machines that the inventory may give: with fewer, it did not answer all of them."
  type        = number
  default     = 1
}
