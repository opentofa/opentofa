# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "host" {
  description = "Machine to protect."
  type        = host
}

variable "tcp_ports" {
  description = "TCP ports open to everyone. Keep the one of SSH."
  type        = set(number)
  default     = [22]

  validation {
    condition     = alltrue([for port in var.tcp_ports : port > 0 && port < 65536 && can(regex("^[0-9]+$", tostring(port)))])
    error_message = "A port is a whole number from 1 to 65535."
  }
}

variable "udp_ports" {
  description = "UDP ports open to everyone."
  type        = set(number)
  default     = []

  validation {
    condition     = alltrue([for port in var.udp_ports : port > 0 && port < 65536 && can(regex("^[0-9]+$", tostring(port)))])
    error_message = "A port is a whole number from 1 to 65535."
  }
}

variable "trusted_interfaces" {
  description = "Interfaces whose traffic is not filtered. They may not exist yet, and a final * matches every name that starts the same way."
  type        = set(string)
  default     = []

  validation {
    condition     = alltrue([for name in var.trusted_interfaces : can(regex("^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$", name)) || can(regex("^[A-Za-z0-9][A-Za-z0-9_.-]{0,13}[*]$", name))])
    error_message = "This is not the name of an interface."
  }
}

variable "rollback" {
  description = "Seconds, from 10 to 600, to open a new connection before the machine puts the former rules back."
  type        = number
  default     = 60
}
