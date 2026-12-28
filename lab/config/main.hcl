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

# The machines of the lab. Their user, their key and the key of the server
# are in the SSH configuration that make lab-plan and make lab-apply give.
host "node1" {
  address = "10.36.10.11"
}

host "node2" {
  address = "10.36.10.12"
}
