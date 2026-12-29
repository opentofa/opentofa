# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# A server of a k3s cluster, without a network: another program provides it.

locals {
  binary = "/usr/local/bin/k3s"
  data   = "/var/lib/rancher/k3s /var/lib/kubelet /etc/rancher/node"
  # Whether there is a token is no secret.
  shared = var.join != null || nonsensitive(var.token != null)
}

resource "download" "k3s" {
  host       = var.host
  path       = local.binary
  url        = "https://github.com/k3s-io/k3s/releases/download/${replace(var.release, "+", "%2B")}/k3s"
  sha256     = var.sha256
  mode       = "0755"
  privileged = true
}

# Not a directory: k3s keeps the password of the node there, with its data.
resource "command" "parent" {
  host       = var.host
  creates    = "/etc/rancher"
  create     = "mkdir -m 0755 /etc/rancher"
  privileged = true
}

resource "directory" "config" {
  host       = var.host
  path       = "/etc/rancher/k3s"
  privileged = true
  depends_on = [command.parent]
}

resource "file" "token" {
  count      = local.shared ? 1 : 0
  host       = var.host
  path       = "${directory.config.path}/token"
  mode       = "0600"
  content    = "${var.token}\n"
  privileged = true
}

resource "file" "config" {
  host       = var.host
  path       = "${directory.config.path}/config.yaml"
  mode       = "0600"
  content    = templatefile("config.yaml.tpl", {
    api_names = var.api_names
    join      = var.join
    token     = local.shared ? file.token[0].path : null
  })
  privileged = true
}

resource "file" "unit" {
  host       = var.host
  path       = "/etc/systemd/system/k3s.service"
  content    = templatefile("k3s.service.tpl", { binary = local.binary })
  privileged = true
}

# The containers outlive the service: its removal, which comes first, leaves them
# to this command.
resource "command" "cluster" {
  host       = var.host
  unless     = "systemctl is-enabled --quiet k3s.service"
  create     = "systemctl enable k3s.service"
  delete     = <<-EOT
    set -e
    systemctl kill --signal=KILL k3s.service || true
    systemctl stop kubepods.slice
    awk '$2 ~ "^/(run/k3s/|run/netns/cni-|var/lib/kubelet/)" { print $2 }' /proc/mounts | sort -r | xargs -r umount --lazy
    rm -rf /run/k3s /run/netns/cni-* /etc/rancher/k3s/k3s.yaml
    ${var.delete_data ? "rm -rf --one-file-system ${local.data}" : ""}
  EOT
  privileged = true
  depends_on = [download.k3s, file.config, file.unit]
}

resource "service" "k3s" {
  host           = var.host
  name           = "k3s.service"
  running        = true
  enabled        = true
  stop_on_delete = true
  privileged     = true
  depends_on     = [command.cluster]
}

resource "check" "api" {
  host       = var.host
  command    = "${local.binary} kubectl get --raw /readyz"
  timeout    = 120
  privileged = true
  depends_on = [service.k3s, action.service_restart.k3s]
}

# A server that only stops still counts for the majority that the others need: it
# leaves the cluster before.
resource "command" "member" {
  count      = var.join == null ? 0 : 1
  host       = var.host
  unless     = "${local.binary} kubectl get node \"$(uname -n | tr A-Z a-z)\""
  create     = "timeout 120 sh -c 'until ${local.binary} kubectl get node \"$(uname -n | tr A-Z a-z)\"; do sleep 2; done'"
  delete     = <<-EOT
    set -e
    ${local.binary} kubectl --server=https://${var.join}:6443 delete node "$(uname -n | tr A-Z a-z)" --ignore-not-found --timeout=120s
    systemctl stop k3s.service
  EOT
  privileged = true
  depends_on = [check.api]
}

action "service_restart" "k3s" {
  host         = var.host
  name         = "k3s.service"
  privileged   = true
  triggered_by = [download.k3s, file.config, file.unit]
}
