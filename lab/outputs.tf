# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

output "machines" {
  description = "Machines of the lab: short name to libvirt domain, IPv4 address and bastion."
  value = {
    for name, m in local.machines : name => {
      domain  = libvirt_domain.machine[name].name
      address = m.address
      bastion = m.bastion
    }
  }
}
