# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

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

run "name" {
  variables {
    name = "vpn-dns"
  }
  assert {
    condition = output.unit == "vpn-dns.service" && file.unit.path == "/etc/systemd/system/vpn-dns.service"
  }
  assert {
    condition = strcontains(file.unit.content, "--conf-file=/etc/vpn-dns/dnsmasq.conf\n")
  }
}

run "names" {
  variables {
    hosts_directories = ["/etc/names", "/srv/names"]
    local_domains     = ["home.example"]
    upstreams         = ["192.0.2.54", "192.0.2.53"]
  }
  assert {
    condition = strcontains(file.config.content, "hostsdir=/etc/names\nhostsdir=/srv/names\nlocal=/home.example/\n")
  }
  assert {
    condition     = strcontains(file.config.content, "server=192.0.2.54\nserver=192.0.2.53\n")
    error_message = "The servers are not in the given order."
  }
  assert {
    condition = directory.hosts["/srv/names"].path == "/srv/names"
  }
}

run "wrong_directory" {
  variables {
    hosts_directories = ["names"]
  }
  expect_error = "absolute"
}

run "wrong_name" {
  variables {
    name = "the dns"
  }
  expect_error = "not the name"
}

run "every_interface" {
  variables {
    interface = "*"
  }
  expect_error = "name of an interface"
}

run "wrong_domain" {
  variables {
    local_domains = ["home/example"]
  }
  expect_error = "name of a domain"
}

run "wrong_upstream" {
  variables {
    upstreams = ["one.example"]
  }
  expect_error = "is an IP address"
}
