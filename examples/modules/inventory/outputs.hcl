# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

output "hosts" {
  description = "Machines by id, for the for_each of a host block: name, address, host_key and labels."
  value       = { for id, same in local.hosts : id => same[0] }

  precondition {
    condition     = length(var.machines) >= var.minimum
    error_message = "The inventory gives fewer machines than the minimum: ${length(var.machines)} instead of ${var.minimum}."
  }
  precondition {
    condition     = length(distinct(local.ids)) == length(local.ids)
    error_message = "Several machines of the inventory have the same id."
  }
  precondition {
    condition     = length(local.unaddressed) == 0
    error_message = "These machines have no address: ${join(", ", local.unaddressed)}."
  }
  precondition {
    condition     = length(distinct(local.addresses)) == length(local.addresses)
    error_message = "Several machines of the inventory have the same address."
  }
}
