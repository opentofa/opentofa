# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

variable "environment" {
  description = "Name shown on the machines."
  type        = string
  default     = "lab"
}

locals {
  settings = "/etc/tofa-lab.conf"
}

# The configuration is copied to each machine of the lab and applied there.
host "node" {
  connection = "local"
}
