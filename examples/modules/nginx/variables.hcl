# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "host" {
  description = "Machine to serve the site from."
  type        = host
}

variable "name" {
  description = "Name of the site, unique on the machine."
  type        = string
  default     = "site"
}

variable "port" {
  description = "Port to listen on."
  type        = number
  default     = 8080
}

variable "page" {
  description = "Page of the site, in HTML."
  type        = string
}
