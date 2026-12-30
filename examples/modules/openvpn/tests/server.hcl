# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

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

run "devices" {
  assert {
    condition = file.allowed["phone"].content == "ifconfig-push 10.8.0.3 255.255.255.0\n"
  }
  assert {
    condition = output.address == "10.8.0.1" && output.devices.laptop == "10.8.0.2"
  }
  assert {
    condition = output.profiles.laptop == "sudo cat /etc/openvpn/vpn/client.conf /etc/openvpn/vpn/devices/laptop.keys"
  }
  assert {
    condition     = directory.devices.mode == "0700"
    error_message = "The keys of the devices can be read."
  }
}

run "no_device" {
  variables {
    devices = {}
  }
  assert {
    condition = length(output.profiles) == 0
  }
}

run "other_server" {
  variables {
    name      = "office"
    port      = 443
    network   = "10.9.1"
    interface = "tun1"
  }
  assert {
    condition = file.server.path == "/etc/openvpn/server/office.conf" && user.server.name == "openvpn-office"
  }
  assert {
    condition = strcontains(file.server.content, "port 443\n") && strcontains(file.server.content, "dev tun1\n") && strcontains(file.server.content, "server 10.9.1.0 ")
  }
  assert {
    condition = strcontains(file.client.content, "remote vpn.example.org 443\n") && output.devices.phone == "10.9.1.3"
  }
}

run "dns" {
  variables {
    dns_domain = "example.org"
  }
  assert {
    condition = strcontains(file.server.content, "push \"dns server 0 address 10.8.0.1\"\n") && strcontains(file.server.content, "push \"dhcp-option DOMAIN example.org\"\n")
  }
}

run "wrong_device_name" {
  variables {
    devices = { "a;reboot" = 2 }
  }
  expect_error = "The name of a device"
}

run "wrong_device_number" {
  variables {
    devices = { laptop = 1 }
  }
  expect_error = "from 2 to 254"
}

run "same_device_number" {
  variables {
    devices = { laptop = 2, phone = 2 }
  }
  expect_error = "the same number"
}

run "wrong_endpoint" {
  variables {
    endpoint = "vpn.example.org\nup /bin/sh"
  }
  expect_error = "endpoint is a name"
}

run "wrong_name" {
  variables {
    name = "../vpn"
  }
  expect_error = "name of the server"
}

run "wrong_port" {
  variables {
    port = 70000
  }
  expect_error = "from 1 to 65535"
}

run "wrong_network" {
  variables {
    network = "10.8.256"
  }
  expect_error = "three numbers from 0 to 255"
}
