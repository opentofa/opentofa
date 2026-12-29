# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

host "vpn" {
  address = "192.0.2.10"
}

variables {
  host      = host.vpn
  interface = "tun0"
}

run "default" {
  assert {
    condition     = strcontains(file.config.content, "interface=tun0\nexcept-interface=lo\nbind-dynamic\n")
    error_message = "The server does not only listen on the interface."
  }
  assert {
    condition     = strcontains(file.config.content, "no-resolv\nserver=127.0.0.53\n")
    error_message = "The other names are not asked to the resolver of the machine."
  }
  assert {
    condition     = !strcontains(file.config.content, "hostsdir=") && !strcontains(file.config.content, "local=")
    error_message = "A directory or a domain is set by default."
  }
  assert {
    condition = file.config.path == "/etc/dns/dnsmasq.conf" && file.unit.path == "/etc/systemd/system/dns.service"
  }
  assert {
    condition     = strcontains(file.unit.content, "User=dns\n") && user.dns.name == "dns"
    error_message = "The server does not run with its own account."
  }
}
