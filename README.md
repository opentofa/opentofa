# opentofa

[![ci](https://github.com/opentofa/opentofa/actions/workflows/ci.yml/badge.svg)](https://github.com/opentofa/opentofa/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/opentofa/opentofa)](https://github.com/opentofa/opentofa/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Declarative configuration management in HCL, with plans, state and providers.

opentofa is the project, `tofa` its command.

## Usage

```bash
tofa validate               # check the configuration of a directory
tofa plan                   # show the changes to make
tofa apply                  # show the changes, then make them once confirmed
tofa apply -auto-approve    # make them without asking
tofa plan -var NAME=VALUE   # give a value to a variable
tofa plan -ssh-config=FILE  # give a configuration file to ssh
tofa -chdir=DIR plan        # go to a directory first, with any command
tofa -version               # show the version
tofa -help                  # show the commands and the options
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

host "me" {
  connection = "local"
}

resource "file" "motd" {
  host    = host.me
  path    = "/etc/motd"
  content = local.motd
}
```

| Block | Content | Reference |
| --- | --- | --- |
| `variable "NAME"` | `type`, `default`, `description`, all optional | `var.NAME` |
| `locals` | any named values | `local.NAME` |
| `host "NAME"` | `connection` (`"ssh"`, the default, or `"local"`), `address` (required unless local), `user`, `port` | `host.NAME` |
| `resource "TYPE" "NAME"` | `host`, optionally `depends_on` and `privileged`, and the arguments of the type | `TYPE.NAME` |

`-var` gives a variable a value that replaces its default, for `validate`,
`plan` and `apply`; it can be repeated. The value of a string is written as
is, and the values of the other types as in HCL: `-var 'ports=[80, 443]'`.
`plan` and `apply` need a value for every variable that a resource uses.

A reference makes a declaration depend on another one; `depends_on` lists
the resources to depend on without using their values. The declarations can
be in any order, but they cannot depend on each other in a cycle.

`tofa validate` checks the syntax, the blocks, the references and the
values, and shows the file and the line of each error. It reaches no host and
does not require the variables to have a value.

The commands work on the configuration of the working directory. `-chdir=DIR`, before the
name of the command, goes to another directory before anything else, as with `tofu`: the
other paths of the command line start from it. Only `validate` takes a path.

Every command exits with 0 when it succeeds, 1 when it fails and 2 when the
command line is wrong.

### Files

`file` is the only type of resource. It manages a regular file:

| Argument | Meaning |
| --- | --- |
| `path` | absolute path; its directory must exist |
| `content` | content of the file |
| `mode` | permissions in octal, `"0644"` by default |

An existing file keeps its owner and its group. A symbolic link or a directory
at that path is an error.

## Hosts

A host is reached with the `ssh` command of the computer that runs
tofa, so its configuration, its `ssh-agent` and its jump hosts apply. `user`
and `port` replace those of the SSH configuration, and `-ssh-config` gives
another configuration file to `plan` and `apply`. Nothing is ever asked: the
key of the host must already be known, and a key with a passphrase must be in
the `ssh-agent`.

For the time of the command, tofa copies a small program, the agent, to
a temporary directory of the host, and deletes it at the end, also when the
connection is lost. The host needs Linux on amd64 or arm64, a POSIX shell,
`gzip`, and a temporary directory that can run programs. It needs neither
Python nor a program that stays installed.

The agent has the rights of the user of the connection. A resource with
`privileged = true` is managed as root, through a `sudo` that must not ask for
a password. The other resources never are.

A host whose connection is `"local"` is the computer that runs tofa.

A resource whose host changes is deleted from the old machine. Renaming a host
that keeps its address changes nothing on the machine. The resources of a host
that is no longer declared are deleted too: the host must still be reachable.

## Plan and apply

`plan` compares the configuration, the state and the machine, and changes
nothing. `apply` shows the same plan and asks before making the changes.

- A resource that is no longer declared is deleted from the machine.
- A file that already exists as declared is adopted: only the state changes.
- A file changed outside of tofa is a drift. The plan shows the
  permissions, the SHA-256 sums and the content, as last applied and as found,
  then what it takes to go back to the declaration.
- `apply` stops at the first failure and keeps what was done. It refuses to
  touch a file that changed since the plan was shown.

The state is kept in `.tofa/`, next to the configuration, and is locked
during an `apply`. It holds the address of the hosts, the paths, the permissions and the SHA-256 sums of
the managed files. The last ten contents applied for each resource are saved
beside it, compressed and **not encrypted**: do not commit this directory.

## Development

Requires [Go](https://go.dev/) 1.27 or later and `make`.

```bash
make build   # bin/tofa, with the agents it copies to the hosts
```

`go build` alone makes a command without agents: it only manages the local
machine, without `privileged`.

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
make lab-plan      # show what lab/config changes on each machine
make lab-apply     # apply lab/config on each machine, without asking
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

`lab/config/` is a tofa configuration to try the command on real
machines. `lab-plan` and `lab-apply` copy it with the built command to
`~/tofa` on each machine and run it there with `sudo`, as its host is
the local machine. The state stays on the machine. To see a drift, change a
file by hand, then run `make lab-plan` again.

OpenTofu keeps its state, and the lab its SSH keys, in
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
