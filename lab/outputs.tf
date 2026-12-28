# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

output "machines" {
  description = "Machines of the lab: short name to libvirt domain and IPv4 address."
  value = {
    for name, m in local.machines : name => {
      domain  = libvirt_domain.machine[name].name
      address = m.address
    }
  }
}
