# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

host "node" {
  address = "192.0.2.10"
}

variables {
  host    = host.node
  kubectl = "/usr/local/bin/k3s kubectl"
}

run "default" {
  assert {
    condition = download.install.url == "https://github.com/fluxcd/flux2/releases/download/v2.10.2/install.yaml"
  }
  assert {
    condition     = length(file.repository) == 0 && length(command.repository) == 0
    error_message = "Flux must follow nothing, unless asked."
  }
}

run "patches" {
  variables {
    patches = [{ patch = "- op: remove", target = { kind = "Deployment" } }]
  }
  assert {
    condition = file.kustomization.content == "{\"patches\":[{\"patch\":\"- op: remove\",\"target\":{\"kind\":\"Deployment\"}}],\"resources\":[\"install.yaml\"]}\n"
  }
}

run "signed_branch" {
  variables {
    repository = {
      url  = "https://example.org/cluster"
      path = "clusters/one"
      public_keys = [
        "-----BEGIN PGP PUBLIC KEY BLOCK-----\none\n-----END PGP PUBLIC KEY BLOCK-----\n",
        "\n-----BEGIN PGP PUBLIC KEY BLOCK-----\ntwo\n-----END PGP PUBLIC KEY BLOCK-----",
      ]
    }
  }
  assert {
    condition = strcontains(file.repository[0].content, "    branch: \"main\"\n") && strcontains(file.repository[0].content, "  path: \"./clusters/one\"\n")
  }
  assert {
    condition     = strcontains(file.repository[0].content, "  verify:\n    mode: HEAD\n    secretRef:\n      name: cluster-signers\n")
    error_message = "The commits are not verified."
  }
  assert {
    condition = strcontains(file.repository[0].content, "  key2.asc: ${base64encode("-----BEGIN PGP PUBLIC KEY BLOCK-----\ntwo\n-----END PGP PUBLIC KEY BLOCK-----\n")}\n")
  }
}

run "tag_without_keys" {
  variables {
    repository = { url = "https://example.org/cluster", path = "one", tag = "v1", public_keys = [] }
  }
  assert {
    condition = strcontains(file.repository[0].content, "    tag: \"v1\"\n") && !strcontains(file.repository[0].content, "branch:")
  }
  assert {
    condition = !strcontains(file.repository[0].content, "verify:") && !strcontains(file.repository[0].content, "kind: Secret")
  }
}

run "private_key" {
  variables {
    repository = {
      url         = "https://example.org/cluster"
      path        = "one"
      public_keys = ["-----BEGIN PGP PRIVATE KEY BLOCK-----\none\n-----END PGP PRIVATE KEY BLOCK-----\n"]
    }
  }
  expect_error = "The keys are public PGP keys"
}

run "private_key_with_the_public_one" {
  variables {
    repository = {
      url         = "https://example.org/cluster"
      path        = "one"
      public_keys = ["-----BEGIN PGP PUBLIC KEY BLOCK-----\none\n-----END PGP PUBLIC KEY BLOCK-----\n-----BEGIN PGP PRIVATE KEY BLOCK-----\nsecret\n"]
    }
  }
  expect_error = "The keys are public PGP keys"
}

run "credentials" {
  variables {
    repository = { url = "https://user:password@example.org/cluster", path = "one", public_keys = [] }
  }
  expect_error = "without credentials"
}

run "path_outside" {
  variables {
    repository = { url = "https://example.org/cluster", path = "one/../..", public_keys = [] }
  }
  expect_error = "a directory of the repository"
}

run "wrong_tag" {
  variables {
    repository = { url = "https://example.org/cluster", path = "one", tag = "-x", public_keys = [] }
  }
  expect_error = "the name of a branch or of a tag"
}

run "without_the_choice_of_keys" {
  variables {
    repository = { url = "https://example.org/cluster", path = "one" }
  }
  expect_error = "\"public_keys\" is required"
}
