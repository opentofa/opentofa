# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

output "address" {
  description = "Address of the server in the VPN."
  value       = local.address
}

output "devices" {
  description = "Addresses of the devices in the VPN."
  value       = { for name, number in var.devices : name => "${var.network}.${number}" }
}

output "profiles" {
  description = "Commands that print the profile of each device on the machine. A profile holds a private key."
  value       = { for name in keys(var.devices) : name => "sudo cat ${file.client.path} ${command.device[name].creates}" }
}
