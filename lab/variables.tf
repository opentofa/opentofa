# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

variable "libvirt_uri" {
  description = "Libvirt connection URI."
  type        = string
}

variable "images" {
  description = "Local paths of the cloud images the machines boot from, by distribution."
  type        = map(string)
}

variable "ssh_public_key" {
  description = "OpenSSH public key allowed to log in to the machines."
  type        = string
}

variable "ssh_host_key" {
  description = "Ed25519 host key shared by the machines: OpenSSH private and public parts."
  type = object({
    private = string
    public  = string
  })
  sensitive = true
}

variable "network_cidr" {
  description = "IPv4 range of the lab network."
  type        = string
  default     = "10.36.10.0/24"
}

variable "nameservers" {
  description = "DNS resolvers of the machines."
  type        = list(string)
  default     = ["1.1.1.1", "1.0.0.1"]
}

variable "machines" {
  description = "Machines of the lab: short name to host number in the network, distribution and size."
  type = map(object({
    host         = number
    distribution = optional(string, "debian")
    vcpu         = optional(number, 2)
    memory_mib   = optional(number, 1024)
    disk_gib     = optional(number, 10)
  }))
  default = {
    node1  = { host = 11 }
    node2  = { host = 12 }
    centos = { host = 13, distribution = "centos", memory_mib = 1536 }
    arch   = { host = 14, distribution = "arch" }
  }
}
