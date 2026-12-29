# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

host "web" {
  address = "192.0.2.10"
}

variables {
  host = host.web
  page = "<h1>Hello</h1>"
}

run "default" {
  assert {
    condition     = strcontains(file.site.content, "listen 8080;")
    error_message = "The site does not listen on the default port."
  }
  assert {
    condition = file.page.content == var.page && file.page.path == "/usr/share/nginx/site/index.html"
  }
}

run "port" {
  variables {
    name = "hello"
    port = 9090
  }
  assert {
    condition = strcontains(file.site.content, "listen 9090;") && file.site.path == "/etc/nginx/conf.d/hello.conf"
  }
  assert {
    condition = output.url == "http://192.0.2.10:9090/"
  }
}

run "wrong_port" {
  variables {
    port = "http"
  }
  expect_error = "a number is required"
}
