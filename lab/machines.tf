# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

locals {
  machines = {
    for name, m in var.machines : name => merge(m, {
      domain  = "tofa-lab-${name}"
      address = cidrhost(var.network_cidr, m.host)
      # Stable MAC derived from the name, so that cloud-init finds the NIC.
      mac = format("52:54:00:%s", join(":", regexall("..", substr(md5("tofa-lab-${name}"), 0, 6))))
    })
  }
}

resource "libvirt_pool" "lab" {
  name = "tofa-lab"
  type = "dir"

  target = {
    path = "/var/lib/libvirt/images/tofa-lab"
  }

  create = {
    build     = true
    start     = true
    autostart = true
  }

  destroy = {
    delete = true
  }
}

resource "libvirt_volume" "base" {
  for_each = toset([for m in local.machines : m.distribution])

  name = basename(var.images[each.key])
  pool = libvirt_pool.lab.name

  target = {
    format = { type = "qcow2" }
  }

  create = {
    content = { url = var.images[each.key] }
  }
}

resource "libvirt_volume" "root" {
  for_each = local.machines

  name     = "${each.key}-root.qcow2"
  pool     = libvirt_pool.lab.name
  capacity = each.value.disk_gib * 1024 * 1024 * 1024

  target = {
    format = { type = "qcow2" }
  }

  backing_store = {
    path   = libvirt_volume.base[each.value.distribution].path
    format = { type = "qcow2" }
  }

  # Another base image or another seed means a new machine: cloud-init only
  # configures the first boot of a disk.
  lifecycle {
    replace_triggered_by = [terraform_data.image[each.key], terraform_data.seed[each.key]]
  }
}

resource "libvirt_cloudinit_disk" "seed" {
  for_each = local.machines

  name = "${each.value.domain}-seed"

  meta_data = yamlencode({
    instance-id    = each.value.domain
    local-hostname = each.key
  })

  user_data = join("\n", ["#cloud-config", yamlencode({
    ssh_pwauth   = false
    disable_root = true
    # Known in advance, so that a machine is recognised once recreated.
    ssh_keys = {
      ed25519_private = var.ssh_host_key.private
      ed25519_public  = var.ssh_host_key.public
    }
    users = [{
      name        = "lab"
      shell       = "/bin/bash"
      sudo        = "ALL=(ALL) NOPASSWD:ALL"
      lock_passwd = true
      ssh_authorized_keys = [join("", [
        each.value.bastion == null ? "" : "from=\"${local.machines[each.value.bastion].address}\" ",
        trimspace(var.ssh_public_key),
      ])]
    }]
  })])

  network_config = yamlencode({
    version = 2
    ethernets = {
      primary = {
        match       = { macaddress = each.value.mac }
        "set-name"  = "eth0"
        addresses   = ["${each.value.address}/${local.prefix}"]
        routes      = [{ to = "0.0.0.0/0", via = local.gateway }]
        nameservers = { addresses = var.nameservers }
      }
    }
  })
}

resource "terraform_data" "image" {
  for_each = local.machines

  input = basename(var.images[each.value.distribution])
}

resource "terraform_data" "seed" {
  for_each = local.machines

  input = sha256(join("\n", [
    libvirt_cloudinit_disk.seed[each.key].meta_data,
    libvirt_cloudinit_disk.seed[each.key].user_data,
    libvirt_cloudinit_disk.seed[each.key].network_config,
  ]))
}

resource "libvirt_volume" "seed" {
  for_each = local.machines

  name = "${each.key}-seed.iso"
  pool = libvirt_pool.lab.name

  create = {
    content = { url = libvirt_cloudinit_disk.seed[each.key].path }
  }

  # The ISO is a temporary file of the provider: only its content matters.
  lifecycle {
    ignore_changes       = [create]
    replace_triggered_by = [terraform_data.seed[each.key]]
  }
}

resource "libvirt_domain" "machine" {
  for_each = local.machines

  name        = each.value.domain
  type        = "kvm"
  vcpu        = each.value.vcpu
  memory      = each.value.memory_mib
  memory_unit = "MiB"
  running     = true

  cpu = {
    mode = "host-passthrough"
  }

  features = {
    acpi = true
    apic = {}
  }

  # UEFI: the Debian cloud images loop at boot under SeaBIOS on q35.
  os = {
    firmware     = "efi"
    type         = "hvm"
    type_arch    = "x86_64"
    type_machine = "q35"
  }

  devices = {
    disks = [
      {
        source = {
          volume = {
            pool   = libvirt_pool.lab.name
            volume = libvirt_volume.root[each.key].name
          }
        }
        target = { bus = "virtio", dev = "vda" }
        driver = { type = "qcow2" }
      },
      {
        device = "cdrom"
        source = {
          volume = {
            pool   = libvirt_pool.lab.name
            volume = libvirt_volume.seed[each.key].name
          }
        }
        target = { bus = "sata", dev = "sda" }
      },
    ]

    interfaces = [
      {
        model = { type = "virtio" }
        mac   = { address = each.value.mac }
        source = {
          network = { network = libvirt_network.lab.name }
        }
      },
    ]

    consoles = [
      {
        target = { type = "serial", port = 0 }
      },
    ]

    rngs = [
      {
        model   = "virtio"
        backend = { random = "/dev/urandom" }
      },
    ]
  }

  lifecycle {
    replace_triggered_by = [libvirt_volume.root[each.key]]
  }
}
