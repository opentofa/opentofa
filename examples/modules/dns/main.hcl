# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# A DNS server for what comes from one interface, such as the one of a VPN, on
# the Debian family. The machine keeps its own DNS.

locals {
  unit = "${var.name}.service"
}

# Without the package "dnsmasq", whose service would take the port 53 of every
# address.
resource "package" "dnsmasq" {
  host       = var.host
  name       = "dnsmasq-base"
  privileged = true
}

resource "user" "dns" {
  host       = var.host
  name       = var.name
  system     = true
  home       = "/nonexistent"
  shell      = "/usr/sbin/nologin"
  privileged = true
}

resource "directory" "config" {
  host       = var.host
  path       = "/etc/${var.name}"
  privileged = true
}

resource "directory" "hosts" {
  for_each   = var.hosts_directories
  host       = var.host
  path       = each.key
  privileged = true
}

resource "file" "config" {
  host = var.host
  path = "${directory.config.path}/dnsmasq.conf"
  content = templatefile("dnsmasq.conf.tpl", {
    name              = var.name
    user              = user.dns.name
    interface         = var.interface
    hosts_directories = var.hosts_directories
    local_domains     = var.local_domains
    upstreams         = var.upstreams
  })
  validate   = "dnsmasq --test --conf-file=%s"
  privileged = true
  depends_on = [package.dnsmasq]
}

resource "file" "unit" {
  host = var.host
  path = "/etc/systemd/system/${local.unit}"
  content = templatefile("dns.service.tpl", {
    name   = var.name
    user   = user.dns.name
    config = file.config.path
  })
  privileged = true
}

resource "service" "dns" {
  host           = var.host
  name           = local.unit
  running        = true
  enabled        = true
  stop_on_delete = true
  privileged     = true
  depends_on     = [file.unit, directory.hosts]
}

action "service_restart" "dns" {
  host         = var.host
  name         = local.unit
  privileged   = true
  triggered_by = [file.config, file.unit]
}
