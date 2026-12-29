# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

host "vpn" {
  address = "192.0.2.10"
}

variables {
  host     = host.vpn
  endpoint = "vpn.example.org"
  devices  = { laptop = 2, phone = 3 }
}

run "default" {
  assert {
    condition = file.server.path == "/etc/openvpn/server/vpn.conf" && service.server.name == "openvpn-server@vpn"
  }
  assert {
    condition     = strcontains(file.server.content, "port 1194\n") && strcontains(file.server.content, "server 10.8.0.0 255.255.255.0 nopool\n")
    error_message = "The server does not have the default port and network."
  }
  assert {
    condition     = strcontains(file.server.content, "ccd-exclusive\n") && strcontains(file.server.content, "crl-verify /etc/openvpn/vpn/revoked dir\n")
    error_message = "The server accepts devices that are not declared."
  }
  assert {
    condition     = !strcontains(file.server.content, "push")
    error_message = "The devices get a DNS server that was not asked."
  }
  assert {
    condition = strcontains(file.client.content, "remote vpn.example.org 1194\n") && strcontains(file.client.content, "verify-x509-name vpn-server name\n")
  }
}
