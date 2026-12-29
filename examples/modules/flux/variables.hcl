# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variable "host" {
  description = "Machine of the cluster."
  type        = host
}

variable "kubectl" {
  description = "Command that acts on the cluster, as root on the machine."
  type        = string
}

variable "release" {
  description = "Release of Flux to install."
  type        = string
  default     = "v2.10.2"
  validation {
    condition     = can(regex("^v[0-9]+[.][0-9]+[.][0-9]+(-[a-z0-9.]+)?$", var.release))
    error_message = "A release looks like v1.2.3."
  }
}

variable "sha256" {
  description = "SHA-256 of the install.yaml file of this release."
  type        = string
  default     = "428a968ef6b2bcb3c2b9b99ec03add8cf2384374c2df3fedb2e8c32e3c8fc374"
}

variable "patches" {
  description = "Kustomize patches to apply to the files of Flux."
  type        = any
  default     = []
}

variable "repository" {
  description = "Public Git repository to follow, and its directory to apply. The commits must be signed by one of the public PGP keys, unless there is none. A tag is followed in place of the branch."
  type = object({
    url         = string
    path        = string
    branch      = optional(string, "main")
    tag         = optional(string)
    public_keys = list(string)
  })
  default = null
  validation {
    condition     = var.repository == null ? true : can(regex("^https?://[A-Za-z0-9.:-]+/[A-Za-z0-9._/-]+$", var.repository.url))
    error_message = "The repository has an HTTP address, without credentials."
  }
  validation {
    condition     = var.repository == null ? true : can(regex("^[A-Za-z0-9][A-Za-z0-9._/-]*$", var.repository.path)) && !strcontains(var.repository.path, "..")
    error_message = "The path is a directory of the repository, from its root."
  }
  validation {
    condition     = var.repository == null ? true : alltrue([for name in [var.repository.branch, var.repository.tag == null ? "none" : var.repository.tag] : can(regex("^[A-Za-z0-9][A-Za-z0-9._/-]*$", name))])
    error_message = "This is not the name of a branch or of a tag."
  }
  # A key that signs is a secret: it must never reach the cluster.
  validation {
    condition     = var.repository == null ? true : alltrue([for key in var.repository.public_keys : can(regex("^\\s*-----BEGIN PGP PUBLIC KEY BLOCK-----", key)) && !strcontains(key, "PRIVATE KEY")])
    error_message = "The keys are public PGP keys, in text form."
  }
}
