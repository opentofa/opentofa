# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

locals {
  profiles = {
    # A conservative baseline. Most values are the defaults of the common
    # distributions: setting them shows a later drift.
    security = {
      "kernel.randomize_va_space"                  = 2
      "kernel.dmesg_restrict"                      = 1
      "kernel.kptr_restrict"                       = 1
      "kernel.yama.ptrace_scope"                   = 1
      "kernel.unprivileged_bpf_disabled"           = 2
      "dev.tty.ldisc_autoload"                     = 0
      "dev.tty.legacy_tiocsti"                     = 0
      "vm.unprivileged_userfaultfd"                = 0
      "fs.protected_hardlinks"                     = 1
      "fs.protected_symlinks"                      = 1
      "fs.protected_fifos"                         = 1
      "fs.protected_regular"                       = 2
      "net.ipv4.tcp_syncookies"                    = 1
      "net.ipv4.icmp_echo_ignore_broadcasts"       = 1
      "net.ipv4.icmp_ignore_bogus_error_responses" = 1
      # No source routing and no ICMP redirects: a machine that routes for
      # others can set these back.
      "net.ipv4.conf.all.accept_source_route"     = 0
      "net.ipv4.conf.default.accept_source_route" = 0
      "net.ipv6.conf.all.accept_source_route"     = 0
      "net.ipv4.conf.all.accept_redirects"        = 0
      "net.ipv4.conf.default.accept_redirects"    = 0
      "net.ipv6.conf.all.accept_redirects"        = 0
      "net.ipv6.conf.default.accept_redirects"    = 0
      "net.ipv4.conf.all.send_redirects"          = 0
      "net.ipv4.conf.default.send_redirects"      = 0
    }

    # Larger queues of pending connections. They are only ceilings.
    network = {
      "net.core.somaxconn"           = 4096
      "net.ipv4.tcp_max_syn_backlog" = 4096
      "net.core.netdev_max_backlog"  = 4096
    }

    # Swaps less, keeps the metadata of the files longer, and writes dirty
    # pages earlier and in smaller batches.
    memory = {
      "vm.swappiness"             = 10
      "vm.vfs_cache_pressure"     = 50
      "vm.dirty_background_ratio" = 5
      "vm.dirty_ratio"            = 15
    }

    # More watchers for the programs that follow many files.
    filesystem = {
      "fs.inotify.max_user_watches"   = 262144
      "fs.inotify.max_user_instances" = 512
    }
  }
}
