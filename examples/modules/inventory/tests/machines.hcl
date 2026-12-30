# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

variables {
  machines = [
    { id = "7", name = "web1", address = "192.0.2.11/24", site = "paris", rack = "p01", role = "web", tags = ["canary"], host_key = "SHA256:QzNuVrA/7kLJ0Zq8sWm3YtXcVb5nDf1gHj2kPo9iUeE" },
    { id = "9", name = "db1", address = "2001:db8::12", site = "rome" },
  ]
}

run "hosts" {
  assert {
    condition = join(",", keys(output.hosts)) == "7,9"
  }
  assert {
    condition     = output.hosts["7"].address == "192.0.2.11" && output.hosts["9"].address == "2001:db8::12"
    error_message = "An address keeps the length of its network."
  }
  assert {
    condition = output.hosts["7"].host_key == "SHA256:QzNuVrA/7kLJ0Zq8sWm3YtXcVb5nDf1gHj2kPo9iUeE" && output.hosts["9"].host_key == null
  }
}

run "labels" {
  assert {
    condition = jsonencode(output.hosts["7"].labels) == jsonencode({ name = "web1", rack = "p01", role = "web", site = "paris", tag_canary = "yes" })
  }
  assert {
    condition     = join(",", keys(output.hosts["9"].labels)) == "name,site"
    error_message = "What the inventory does not tell has a label."
  }
}

run "json" {
  variables {
    machines = jsondecode("[{\"id\": 3, \"name\": \"web3\", \"address\": \"192.0.2.13\", \"serial\": \"x\"}]")
  }
  assert {
    condition = output.hosts["3"].name == "web3"
  }
}

run "csv" {
  variables {
    machines = csvdecode("id,name,address,rack,role,host_key\n4,web4,192.0.2.14,p02,,\n5,web5,192.0.2.15,p02,web,\n")
  }
  assert {
    condition = length(output.hosts) == 2 && output.hosts["5"].labels.rack == "p02"
  }
  assert {
    condition     = output.hosts["4"].host_key == null && join(",", keys(output.hosts["4"].labels)) == "name,rack"
    error_message = "An empty field is not left out."
  }
}

run "nothing" {
  variables {
    machines = []
  }
  expect_error = "0 instead of 1"
}

run "nothing_allowed" {
  variables {
    machines = []
    minimum  = 0
  }
  assert {
    condition = length(output.hosts) == 0
  }
}

run "part_of_the_machines" {
  variables {
    minimum = 3
  }
  expect_error = "2 instead of 3"
}

run "same_id" {
  variables {
    machines = [{ id = "1", name = "a", address = "192.0.2.1" }, { id = "1", name = "b", address = "192.0.2.2" }]
  }
  expect_error = "the same id"
}

run "same_address" {
  variables {
    machines = [{ id = "1", name = "a", address = "192.0.2.1/24" }, { id = "2", name = "b", address = "192.0.2.1" }]
  }
  expect_error = "the same address"
}

run "no_address" {
  variables {
    machines = [{ id = "1", name = "a", address = "192.0.2.1" }, { id = "2", name = "b" }, { id = "3", name = "c", address = "" }]
  }
  expect_error = "no address: b, c"
}

run "no_id" {
  variables {
    machines = [{ id = "", name = "a", address = "192.0.2.1" }]
  }
  expect_error = "Each machine has an id"
}
