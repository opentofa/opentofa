# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "host" {
  description = "Machine that runs the server."
  type        = host
}

variable "interface" {
  description = "Interface that the questions come from, and the only one that gets answers. It may not exist yet."
  type        = string

  # dnsmasq accepts an interface without a name, or with a *.
  validation {
    condition     = can(regex("^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$", var.interface))
    error_message = "This is not the name of an interface."
  }
}

variable "name" {
  description = "Name of the unit, of its account and of its directory in /etc."
  type        = string
  default     = "dns"
}

variable "hosts_directories" {
  description = "Directories of the files that give the names, in the format of /etc/hosts. Their parents must exist."
  type        = set(string)
  default     = []
}

variable "local_domains" {
  description = "Domains that are only answered from these files: a question about them never leaves the machine."
  type        = set(string)
  default     = []

  validation {
    condition     = alltrue([for name in var.local_domains : can(regex("^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$", name))])
    error_message = "This is not the name of a domain."
  }
}

variable "upstreams" {
  description = "Addresses of the servers that answer for every other name. The default is the resolver of systemd on the machine."
  type        = list(string)
  default     = ["127.0.0.53"]

  validation {
    condition     = alltrue([for address in var.upstreams : can(regex("^[0-9A-Fa-f.:]+(#[0-9]+)?$", address))])
    error_message = "A server is an IP address, with # and its port when it is not 53."
  }
}
