# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "host" {
  description = "Machine to run the server on."
  type        = host
}

variable "endpoint" {
  description = "Name or IPv4 address that the devices connect to."
  type        = string

  validation {
    condition     = can(regex("^[a-z0-9]([a-z0-9-]*[a-z0-9])?([.][a-z0-9]([a-z0-9-]*[a-z0-9])?)*$", var.endpoint))
    error_message = "The endpoint is a name or an IPv4 address, in lower case."
  }
}

variable "devices" {
  description = "Devices allowed on the VPN: their name, and the last number of their address, from 2 to 254."
  type        = map(number)
  default     = {}

  validation {
    condition     = alltrue([for name in keys(var.devices) : can(regex("^[a-z0-9][a-z0-9-]{0,31}$", name))])
    error_message = "The name of a device is made of at most 32 letters, digits and -."
  }
  validation {
    condition     = alltrue([for number in values(var.devices) : contains(range(2, 255), number)])
    error_message = "The number of a device is from 2 to 254."
  }
  validation {
    condition     = length(toset(values(var.devices))) == length(var.devices)
    error_message = "Two devices have the same number."
  }
}

variable "name" {
  description = "Name of the server, unique on the machine."
  type        = string
  default     = "vpn"

  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9-]{0,14}$", var.name))
    error_message = "The name of the server is made of at most 15 letters, digits and -."
  }
}

variable "port" {
  description = "UDP port to listen on."
  type        = number
  default     = 1194

  validation {
    condition     = var.port > 0 && var.port < 65536 && can(regex("^[0-9]+$", tostring(var.port)))
    error_message = "A port is a whole number from 1 to 65535."
  }
}

variable "network" {
  description = "First three numbers of the network of the VPN, a /24. The server has its first address."
  type        = string
  default     = "10.8.0"

  validation {
    condition     = can(regex("^[0-9]+[.][0-9]+[.][0-9]+$", var.network)) && alltrue([for part in split(".", var.network) : contains([for n in range(256) : tostring(n)], part)])
    error_message = "The network is made of three numbers from 0 to 255, such as 10.8.0."
  }
}

variable "interface" {
  description = "Network interface of the VPN on the machine."
  type        = string
  default     = "tun0"

  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9-]{0,14}$", var.interface))
    error_message = "This is not the name of an interface."
  }
}

variable "dns_domain" {
  description = "Domain whose names the devices ask to the server, where a DNS server must answer."
  type        = string
  default     = null

  validation {
    condition     = var.dns_domain == null || can(regex("^[a-z0-9]([a-z0-9-]*[a-z0-9])?([.][a-z0-9]([a-z0-9-]*[a-z0-9])?)*$", var.dns_domain))
    error_message = "This is not the name of a domain, in lower case."
  }
}
