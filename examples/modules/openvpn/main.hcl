# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# An OpenVPN server that gives access to its machine only, on the Debian family.
# The private keys are made on the machine: tofa never reads them.

locals {
  address = "${var.network}.1"
  service = "openvpn-server@${var.name}"
  socket  = "/run/openvpn-server/${var.name}.sock"
}

resource "package" "openvpn" {
  host       = var.host
  name       = "openvpn"
  privileged = true
}

resource "package" "openssl" {
  host       = var.host
  name       = "openssl"
  privileged = true
}

# Speaks to the server, to disconnect a device.
resource "package" "socat" {
  host       = var.host
  name       = "socat"
  privileged = true
}

resource "user" "server" {
  host       = var.host
  name       = "openvpn-${var.name}"
  system     = true
  home       = "/nonexistent"
  shell      = "/usr/sbin/nologin"
  privileged = true
}

resource "directory" "server" {
  host       = var.host
  path       = "/etc/openvpn/${var.name}"
  privileged = true
  depends_on = [package.openvpn]
}

resource "directory" "allowed" {
  host       = var.host
  path       = "${directory.server.path}/allowed"
  privileged = true
}

resource "directory" "revoked" {
  host       = var.host
  path       = "${directory.server.path}/revoked"
  privileged = true
}

resource "directory" "devices" {
  host       = var.host
  path       = "${directory.server.path}/devices"
  mode       = "0700"
  privileged = true
}

resource "file" "openssl" {
  host       = var.host
  path       = "${directory.server.path}/openssl.cnf"
  content    = file("openssl.cnf")
  privileged = true
}

resource "command" "tls_crypt" {
  host       = var.host
  creates    = "${directory.server.path}/tls-crypt.key"
  create     = "umask 077 && openvpn --genkey tls-crypt ${directory.server.path}/tls-crypt.key"
  delete     = "rm -f ${directory.server.path}/tls-crypt.key"
  privileged = true
}

# Without its authority, a revoked certificate is worth nothing: the list goes too.
resource "command" "authority" {
  host       = var.host
  creates    = "${directory.server.path}/ca.crt"
  create     = <<-EOT
    set -eu
    umask 077
    cd ${directory.server.path}
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -noenc -days 7300 \
      -config ${file.openssl.path} -extensions ca -subj "/CN=${var.name}-ca" -keyout ca.key -out ca.new
    chmod 0644 ca.new
    mv ca.new ca.crt
  EOT
  delete     = "cd ${directory.server.path} && rm -f ca.crt ca.key ${directory.revoked.path}/*"
  privileged = true
  depends_on = [package.openssl]
}

resource "command" "server" {
  host       = var.host
  creates    = "${directory.server.path}/server.crt"
  create     = <<-EOT
    set -eu
    umask 077
    cd ${directory.server.path}
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -noenc -days 3650 \
      -CA ${command.authority.creates} -CAkey ca.key \
      -config ${file.openssl.path} -extensions server -subj "/CN=${var.name}-server" -keyout server.key -out server.new
    chmod 0644 server.new
    mv server.new server.crt
  EOT
  delete     = "cd ${directory.server.path} && rm -f server.crt server.key"
  privileged = true
  depends_on = [user.server]
}

resource "file" "server" {
  host = var.host
  path = "/etc/openvpn/server/${var.name}.conf"
  content = templatefile("server.conf.tpl", {
    address    = local.address
    directory  = directory.server.path
    dns_domain = var.dns_domain
    interface  = var.interface
    network    = var.network
    port       = var.port
    socket     = local.socket
    user       = user.server.name
  })
  privileged = true
  depends_on = [command.server, command.tls_crypt, directory.allowed, directory.revoked]
}

resource "service" "server" {
  host           = var.host
  name           = local.service
  running        = true
  enabled        = true
  stop_on_delete = true
  privileged     = true
  depends_on     = [file.server]
}

action "service_restart" "server" {
  host         = var.host
  name         = local.service
  privileged   = true
  triggered_by = [file.server, command.server, command.tls_crypt]
}

resource "check" "server" {
  host       = var.host
  command    = "echo state | socat -t 5 - UNIX-CONNECT:${local.socket} | grep -q CONNECTED,SUCCESS"
  timeout    = 15
  privileged = true
  depends_on = [service.server, package.socat, action.service_restart.server]
}
