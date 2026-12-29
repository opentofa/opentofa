# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "host" {
  description = "Machine whose SSH server is configured, reached over SSH."
  type        = host
}

variable "settings" {
  description = "Settings by sshd_config keyword, written as sshd -T prints them. A boolean is written yes or no."
  type        = map(string)

  validation {
    condition     = alltrue([for name, value in var.settings : can(regex("^[A-Za-z0-9]+$", name)) && !strcontains(value, "\n")])
    error_message = "A setting is a keyword and a value on one line."
  }
  # What this module cannot verify, what a socket unit may decide instead of
  # sshd, and what would always cut the access.
  validation {
    condition     = alltrue([for name in keys(var.settings) : !contains(["include", "match", "port", "listenaddress", "addressfamily", "pubkeyauthentication"], lower(name))])
    error_message = "This module does not manage Include, Match, Port, ListenAddress, AddressFamily and PubkeyAuthentication."
  }
  # sshd would silently ignore the second one.
  validation {
    condition     = length(toset([for name in keys(var.settings) : lower(name)])) == length(var.settings)
    error_message = "A keyword is given twice, with another case."
  }
}

variable "name" {
  description = "Name of the file in /etc/ssh/sshd_config.d. sshd keeps the first value it reads: it comes before the other files."
  type        = string
  default     = "00-tofa"

  validation {
    condition     = can(regex("^[A-Za-z0-9][A-Za-z0-9_-]*$", var.name))
    error_message = "The name of the file is made of letters, digits, _ and -, without its extension."
  }
}

variable "service" {
  description = "Unit of the SSH server: ssh on Debian, sshd on Red Hat."
  type        = string
  default     = "ssh"

  validation {
    condition     = can(regex("^[A-Za-z0-9@_.-]+$", var.service))
    error_message = "This is not the name of a unit."
  }
}

variable "rollback" {
  description = "Seconds to wait for a new connection before the machine puts the previous settings back, from 10 to 600."
  type        = number
  default     = 60
}
