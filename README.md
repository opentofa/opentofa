# opentofa

[![ci](https://github.com/opentofa/opentofa/actions/workflows/ci.yml/badge.svg)](https://github.com/opentofa/opentofa/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/opentofa/opentofa)](https://github.com/opentofa/opentofa/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Declarative configuration management in HCL, with plans, state and providers.

opentofa is the project, `tofa` its command.

## Usage

```bash
tofa validate  # check the configuration of a directory
tofa -version  # show the version
tofa -help     # show the commands and the options
```

## Configuration

A configuration is made of the `.hcl` files of a directory. Hidden files and
subdirectories are ignored, and the names of the files do not matter.

```hcl
variable "domain" {
  description = "Domain of the machines."
  type        = string
  default     = "example.org"
}

locals {
  motd = "Welcome to ${var.domain}\n"
}

host "web1" {
  address = "web1.${var.domain}"
  user    = "deploy"
  port    = 22
}

resource "file" "motd" {
  host    = host.web1
  path    = "/etc/motd"
  content = local.motd
}
```

| Block | Content | Reference |
| --- | --- | --- |
| `variable "NAME"` | `type`, `default`, `description`, all optional | `var.NAME` |
| `locals` | any named values | `local.NAME` |
| `host "NAME"` | `address`, and optionally `user` and `port` | `host.NAME` |
| `resource "TYPE" "NAME"` | `host`, optionally `depends_on`, and any other argument | `TYPE.NAME` |

A reference makes a declaration depend on another one; `depends_on` lists
the resources to depend on without using their values. The declarations can
be in any order, but they cannot depend on each other in a cycle.

`tofa validate` checks the syntax, the blocks, the references and the
values, and shows the file and the line of each error. It reaches no host,
does not require the variables to be set, and does not check the types of the
resources nor their arguments. It exits with 0 when the configuration is
valid, 1 when it is not and 2 when the command line is wrong.

## Development

Requires [Go](https://go.dev/) 1.27 or later and `make`.

```bash
make build   # bin/tofa
```

`make help` lists the targets.

## Tests

```bash
make test   # unit and functional tests
```

The functional tests build the command and run it.

## Code quality

```bash
make format-check   # gofmt and goimports, without modifying files
make lint           # golangci-lint, go mod tidy -diff
make format         # apply gofmt and goimports
```

golangci-lint is pinned in `tools/golangci-lint/go.mod` and built by
`go tool` the first time it runs: there is nothing else to install.

## Lab

The lab runs two Debian 13 machines on their own libvirt network. It is
described in `lab/` with [OpenTofu](https://opentofu.org/).

```bash
make lab-up        # create or start the machines, wait for SSH
make lab-status    # state, address and SSH access of the machines
make lab-down      # stop the machines, keep their disks
make lab-destroy   # delete the machines, their disks and the network
```

It requires `virsh`, `jq`, `curl` and OpenSSH, and an account allowed to use
`qemu:///system` with KVM and UEFI firmware (OVMF). OpenTofu is installed by
`make prepare`, which `lab-up` and `lab-destroy` run first: the pinned version
goes into `.bin/`, once its SHA-256 sum is checked. The first start also
downloads the pinned Debian image and checks its SHA-512 sum.

| Machine | Address |
| --- | --- |
| `node1` | `10.36.10.11` |
| `node2` | `10.36.10.12` |

The state and the SSH keys of the lab are kept in
`~/.local/state/tofa-lab`. The `lab` user can use `sudo` without a
password:

```bash
ssh -i ~/.local/state/tofa-lab/id_ed25519 \
  -o UserKnownHostsFile=~/.local/state/tofa-lab/known_hosts \
  lab@10.36.10.11
```

The number of machines, their size, the network range and the DNS resolvers
are variables of `lab/variables.tf`; override them in
`lab/terraform.tfvars`, which git ignores.

## Release archives

```bash
make snapshot   # dist/: one archive per platform and their SHA-256 sums
```

[GoReleaser](https://goreleaser.com/) builds what a release ships, for
the current commit and without publishing anything.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
