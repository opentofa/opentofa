# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

host "web" {
  address = "192.0.2.10"
}

variables {
  host     = host.web
  settings = { PasswordAuthentication = false, MaxAuthTries = 3, X11Forwarding = "no", PermitTunnel = true }
}

run "default" {
  assert {
    condition     = file.settings.content == "MaxAuthTries 3\nPasswordAuthentication no\nPermitTunnel yes\nX11Forwarding no\n"
    error_message = "The settings are not written as sshd reads them."
  }
  assert {
    condition     = output.path == "/etc/ssh/sshd_config.d/00-tofa.conf"
    error_message = "The file does not come before the other ones."
  }
}

run "name" {
  variables {
    name = "05-access"
  }
  assert {
    condition = output.path == "/etc/ssh/sshd_config.d/05-access.conf"
  }
}

run "no_setting" {
  variables {
    settings = {}
  }
  assert {
    condition = file.settings.content == ""
  }
}

run "value_on_two_lines" {
  variables {
    settings = { MaxAuthTries = "3\nPort 2222" }
  }
  expect_error = "a value on one line"
}

run "wrong_name" {
  variables {
    name = "../sshd"
  }
  expect_error = "name of the file"
}

run "refused_keyword" {
  variables {
    settings = { Port = 2222 }
  }
  expect_error = "does not manage"
}

run "refused_keyword_in_lower_case" {
  variables {
    settings = { pubkeyauthentication = false }
  }
  expect_error = "does not manage"
}

run "keyword_given_twice" {
  variables {
    settings = { MaxAuthTries = 3, maxauthtries = 6 }
  }
  expect_error = "given twice"
}

run "wrong_rollback" {
  variables {
    rollback = 5
  }
  expect_error = "from 10 to 600"
}
