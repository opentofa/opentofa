# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

output "table" {
  description = "Table of nftables that holds the rules."
  value       = nftables.firewall.table
}
