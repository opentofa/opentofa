# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# Flux, installed once in a cluster: it can then upgrade itself. It applies a
# directory of a public Git repository.

locals {
  # A cluster that does not answer is not one without Flux.
  answers    = "${var.kubectl} get --raw /readyz >/dev/null || exit 75"
  directory  = "/usr/local/share/flux"
  components = "source-controller kustomize-controller helm-controller"
  install    = "${var.kubectl} apply --server-side --force-conflicts --kustomize ${local.directory}"
  follow     = "${var.kubectl} apply --server-side --force-conflicts --field-manager=tofa --filename ${local.directory}/repository.yaml"
}

resource "directory" "flux" {
  host       = var.host
  path       = local.directory
  privileged = true
}

resource "download" "install" {
  host       = var.host
  path       = "${directory.flux.path}/install.yaml"
  url        = "https://github.com/fluxcd/flux2/releases/download/${var.release}/install.yaml"
  sha256     = var.sha256
  privileged = true
}

resource "file" "kustomization" {
  host       = var.host
  path       = "${directory.flux.path}/kustomization.yaml"
  content    = "${jsonencode({ resources = ["install.yaml"], patches = var.patches })}\n"
  privileged = true
}

resource "command" "install" {
  host       = var.host
  unless     = "${local.answers}; ${var.kubectl} --namespace flux-system get deployment ${local.components}"
  create     = local.install
  privileged = true
  depends_on = [download.install, file.kustomization]
}

resource "check" "ready" {
  host       = var.host
  command    = "${var.kubectl} --namespace flux-system wait deployment ${local.components} --for=condition=Available --timeout=5s"
  timeout    = 300
  privileged = true
  depends_on = [command.install]
}

resource "file" "repository" {
  count      = var.repository == null ? 0 : 1
  host       = var.host
  path       = "${directory.flux.path}/repository.yaml"
  content    = templatefile("repository.yaml.tpl", { repository = var.repository })
  privileged = true
}

# Compares the cluster itself: what is changed there by hand is seen.
resource "command" "repository" {
  count      = var.repository == null ? 0 : 1
  host       = var.host
  unless     = "${local.answers}; ${var.kubectl} diff --server-side --force-conflicts --field-manager=tofa --filename ${file.repository[0].path}"
  create     = local.follow
  privileged = true
  depends_on = [check.ready]
}

# On demand: installs these files again, over a Flux that does not work anymore.
action "command" "repair" {
  host       = var.host
  command    = local.install
  privileged = true
}
