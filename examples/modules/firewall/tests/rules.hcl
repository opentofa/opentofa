# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

host "web" {
  address = "192.0.2.10"
}

variables {
  host = host.web
}

run "default" {
  assert {
    condition     = strcontains(nftables.firewall.rules, "tcp dport { 22 } accept")
    error_message = "The port of SSH is not open."
  }
  assert {
    condition     = length(split("policy drop;", nftables.firewall.rules)) == 3
    error_message = "What enters and what is routed must be refused by default."
  }
  assert {
    condition     = !strcontains(nftables.firewall.rules, "udp dport {")
    error_message = "A UDP port is open."
  }
  assert {
    condition = output.table == "inet firewall"
  }
}
