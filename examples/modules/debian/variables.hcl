# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "host" {
  description = "Machine to install, whose `host_key` is the one that the live system shows on its console."
  type        = host
}

variable "device" {
  description = "Disk to install, by a name that does not change: /dev/disk/by-id/NAME or /dev/disk/by-path/NAME."
  type        = string
}

variable "hostname" {
  description = "Name of the machine."
  type        = string
}

variable "authorized_keys" {
  description = "Public SSH keys that let root in. One of them is accepted by the live system."
  type        = set(string)

  validation {
    condition     = length(var.authorized_keys) > 0
    error_message = "Without any key, nobody could enter the machine."
  }
}

variable "root_size" {
  description = "Size of the partition of the system, as in 40G. The rest is then a partition for the data."
  type        = string
  default     = null
}

variable "erase" {
  description = "Fingerprint of what the disk holds, that the plan tells, when it is not empty."
  type        = string
  default     = null
}

variable "restart_timeout" {
  description = "Seconds to wait for Debian after the restart."
  type        = number
  default     = 900
}
