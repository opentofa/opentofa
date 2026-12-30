# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# Closes every port of a machine but the given ones, over IPv4 and IPv6, on the
# distributions that have a package named nftables.

resource "package" "nftables" {
  host       = var.host
  name       = "nftables"
  privileged = true
}

resource "nftables" "firewall" {
  host  = var.host
  table = "inet firewall"
  rules = templatefile("rules.nft.tpl", {
    tcp_ports          = var.tcp_ports
    udp_ports          = var.udp_ports
    trusted_interfaces = var.trusted_interfaces
  })
  privileged = true
  # Rules that close the port of SSH are undone. No rule can cut the access to
  # a local machine, which refuses a rollback.
  rollback   = var.host.address == null ? null : var.rollback
  depends_on = [package.nftables]
}
