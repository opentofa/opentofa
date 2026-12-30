# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

locals {
  gateway = cidrhost(var.network_cidr, 1)
  prefix  = tonumber(split("/", var.network_cidr)[1])
}

resource "libvirt_network" "lab" {
  name = "tofa-lab"

  bridge = {
    name = "virbr-rsl-lab"
  }

  forward = {
    mode = "nat"
  }

  # The addresses are static and a DNS server of the host may already listen
  # on every bridge: libvirt runs no dnsmasq for this network.
  dns = {
    enable = "no"
  }

  ips = [
    {
      address = local.gateway
      prefix  = local.prefix
    },
  ]
}
