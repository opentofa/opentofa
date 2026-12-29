# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

host "web" {
  address = "192.0.2.10"
}

host "me" {
  connection = "local"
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

run "ports" {
  variables {
    tcp_ports = [443, 22, 80, 443]
    udp_ports = [1194]
  }
  assert {
    condition     = strcontains(nftables.firewall.rules, "tcp dport { 22, 80, 443 } accept")
    error_message = "The ports are not sorted, or not all open once."
  }
  assert {
    condition = strcontains(nftables.firewall.rules, "udp dport { 1194 } accept")
  }
}

run "no_port" {
  variables {
    tcp_ports = []
  }
  assert {
    condition     = !strcontains(nftables.firewall.rules, "tcp dport")
    error_message = "nft refuses an empty list of ports."
  }
}

run "trusted_interface" {
  variables {
    trusted_interfaces = ["tun*"]
  }
  assert {
    condition     = length(split("iifname \"tun*\" accept", nftables.firewall.rules)) == 3
    error_message = "The interface must be trusted for what enters and for what is routed."
  }
}

# A local machine has no address, and refuses a rollback.
run "local_machine" {
  variables {
    host = host.me
  }
  assert {
    condition = strcontains(nftables.firewall.rules, "tcp dport { 22 } accept")
  }
}

run "wrong_port" {
  variables {
    tcp_ports = ["ssh"]
  }
  expect_error = "a number is required"
}

run "port_that_does_not_exist" {
  variables {
    udp_ports = [70000]
  }
  expect_error = "from 1 to 65535"
}

run "part_of_a_port" {
  variables {
    tcp_ports = [22, 80.5]
  }
  expect_error = "whole number"
}

run "wrong_interface" {
  variables {
    trusted_interfaces = ["tun0\" accept"]
  }
  expect_error = "name of an interface"
}

run "wrong_rollback" {
  variables {
    rollback = 5
  }
  expect_error = "Invalid rollback"
}
