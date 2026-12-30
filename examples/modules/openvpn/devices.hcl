# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# The devices. The profile of one is its settings, then its keys. To give a device
# new keys, delete its .keys file on the machine and apply.

locals {
  # Refuses the certificate of a device, then disconnects the device. The server
  # must be able to read the file: it ignores the others.
  revoke = {
    for name in keys(var.devices) : name => <<-EOT
      set -eu
      umask 077
      cd ${directory.devices.path}
      if [ -s ${name}.crt ]; then
        serial=$(openssl x509 -in ${name}.crt -noout -serial | cut -d= -f2)
        install -m 0644 /dev/null ${directory.revoked.path}/$(printf %d "0x$serial")
      fi
      if [ -S ${local.socket} ]; then
        echo "kill ${name}" | socat -t 5 - UNIX-CONNECT:${local.socket} > /dev/null
      fi
    EOT
  }
}

resource "file" "client" {
  host = var.host
  path = "${directory.server.path}/client.conf"
  content = templatefile("client.conf.tpl", {
    endpoint = var.endpoint
    port     = var.port
    server   = "${var.name}-server"
  })
  privileged = true
}

# The serial number is a time: the server compares it in decimal, and the shell
# can convert it.
resource "command" "device" {
  for_each   = var.devices
  host       = var.host
  creates    = "${directory.devices.path}/${each.key}.keys"
  create     = <<-EOT
    ${local.revoke[each.key]}
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -noenc -days 3650 \
      -CA ${command.authority.creates} -CAkey ${directory.server.path}/ca.key -set_serial "$(date +%s%N)" \
      -config ${file.openssl.path} -extensions client -subj "/CN=${each.key}" -keyout ${each.key}.key -out ${each.key}.crt
    {
      echo "<ca>" && cat ${command.authority.creates} && echo "</ca>"
      echo "<cert>" && cat ${each.key}.crt && echo "</cert>"
      echo "<key>" && cat ${each.key}.key && echo "</key>"
      echo "<tls-crypt>" && cat ${command.tls_crypt.creates} && echo "</tls-crypt>"
    } > ${each.key}.new
    rm ${each.key}.key
    mv ${each.key}.new ${each.key}.keys
  EOT
  delete     = <<-EOT
    ${local.revoke[each.key]}
    rm -f ${each.key}.keys ${each.key}.crt ${each.key}.key ${each.key}.new
  EOT
  privileged = true
  depends_on = [package.socat]
}

resource "file" "allowed" {
  for_each   = var.devices
  host       = var.host
  path       = "${directory.allowed.path}/${each.key}"
  content    = "ifconfig-push ${var.network}.${each.value} 255.255.255.0\n"
  privileged = true
  depends_on = [command.device]
}
