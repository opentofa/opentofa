# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

host "web" {
  address  = "192.0.2.10"
  host_key = "SHA256:PhMQDKrTjWAF6hCqWYzCXqUfWMXjUHGCPzOAQbcQdpM"
}

variables {
  host            = host.web
  device          = "/dev/disk/by-id/nvme-one"
  hostname        = "web1"
  authorized_keys = ["ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBjzr165eV8/+awuNBdHAAZW1Deg4qUrYlgz/wMx9l8w admin"]
}

run "default" {
  assert {
    condition     = system.debian.disk == var.device && system.debian.hostname == "web1"
    error_message = "Debian is not installed on the disk that is prepared."
  }
  assert {
    condition     = disk.system.erase == null
    error_message = "What the disk holds is erased without being asked."
  }
}

run "part_of_the_disk" {
  variables {
    root_size = "40G"
  }
  assert {
    condition = disk.system.root_size == "40G"
  }
}

run "name_that_changes" {
  variables {
    device = "/dev/sda"
  }
  expect_error = "by-id"
}

run "nobody_enters" {
  variables {
    authorized_keys = []
  }
  expect_error = "nobody could enter the machine"
}
