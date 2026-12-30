# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# Hosts from the machines of an inventory, with labels for their site, rack, role and tags.

locals {
  ids       = [for machine in var.machines : machine.id]
  addresses = [for machine in var.machines : split("/", machine.address)[0] if machine.address != null && machine.address != ""]
  # A machine that is left out would lose what it has: they are named instead.
  unaddressed = [for machine in var.machines : coalesce(machine.name, machine.id) if machine.address == null || machine.address == ""]

  hosts = { for machine in var.machines : machine.id => {
    name = coalesce(machine.name, machine.id)
    # An address that is missing is refused with the names of all those that have none.
    address  = split("/", coalesce(machine.address, "none"))[0]
    host_key = machine.host_key == "" ? null : machine.host_key
    labels = merge(
      { for tag in coalesce(machine.tags, []) : "tag_${tag}" => "yes" },
      { for name, value in { name = machine.name, site = machine.site, rack = machine.rack, role = machine.role } : name => value if value != null && value != "" },
    )
  }... }
}
