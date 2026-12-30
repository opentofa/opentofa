<h1 align="center">
  <img src="https://raw.githubusercontent.com/opentofa/brand-artifacts/refs/heads/main/full/with-bg/PNG/on-dark.png" alt="opentofa" width="640">
</h1>

<p align="center">
  <a href="https://github.com/opentofa/opentofa/actions/workflows/ci.yml"><img src="https://github.com/opentofa/opentofa/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
  <a href="https://github.com/opentofa/opentofa/releases"><img src="https://img.shields.io/github/v/release/opentofa/opentofa" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License: MIT"></a>
</p>

<p align="center">
  Declarative configuration management in HCL, with plans, state and providers.
</p>

opentofa is the project, `tofa` its command.

## Usage

```bash
tofa init                             # install the published providers and the remote modules
tofa init -platform=linux_arm64       # also for a machine that runs one of them
tofa get                              # install the remote modules only
tofa login HOST                       # keep the token of a registry of providers
tofa logout HOST                      # forget it
tofa providers                        # show which module needs which provider
tofa validate                         # check the configuration of a directory; -json too
tofa test                             # run the tests of a configuration or a module
tofa test -machine HOST=ADDRESS       # also apply them on a disposable machine
tofa docs                             # show the documentation of a module, in Markdown or JSON
tofa console                          # show the values of expressions
tofa graph                            # show what waits for what, in the DOT language
tofa fmt [PATH...]                    # write the files in the canonical format
tofa plan                             # show the changes to make
tofa apply                            # show the changes, then make them once confirmed
tofa apply -auto-approve              # make them without asking
tofa plan -out=FILE                   # save the plan
tofa plan -json                       # show the changes to another program
tofa plan -destroy                    # show what destroy removes
tofa plan -detailed-exitcode          # exit with 2 when there are changes to make
tofa show FILE                        # show a saved plan
tofa show                             # show the state, for a person
tofa apply FILE                       # make its changes, without asking
tofa destroy                          # remove all that is managed, once confirmed
tofa apply -wave=N                    # change N machines, then the next ones
tofa apply -wave=N -max-failures=20%  # as long as few of them fail
tofa apply -parallelism=N             # do at most N operations at the same time
tofa run ACTION                       # do an action, once confirmed
tofa show -json                       # show the state to another program
tofa history                          # show who changed the state, and what was done; -json too
tofa state list                       # list the addresses of what is managed
tofa state show ADDRESS               # show what the state has about one of them
tofa state pull                       # write the whole state, as it is kept
tofa state push FILE                  # replace the whole state
tofa state mv FROM TO                 # give another address to what is managed
tofa state replace-provider FROM TO   # follow the new name of a provider
tofa state rm ADDRESS...              # stop managing resources, a module or a host
tofa refresh                          # record what is there in the state, and change nothing else
tofa taint ADDRESS                    # make the next apply replace an object
tofa untaint ADDRESS                  # keep it after all
tofa import ADDRESS ID                # start managing an object that exists
tofa discover HOST -package=NAME      # write what declares a package as it is
tofa init -migrate-state              # move the state to where the configuration keeps it
tofa workspace new NAME               # keep another state of the same configuration
tofa workspace select NAME            # go to it; list, show and delete too
tofa push                             # send a state that a former command could not send
tofa force-unlock ID                  # remove the lock of a command that was killed
tofa plan -var NAME=VALUE             # give a value to a variable
tofa plan -unit=NAME                  # of a stack, work on one unit only
tofa apply -host=NAME                 # work on some hosts only, by their name
tofa apply -label NAME=VALUE          # or by their labels
tofa plan -ssh-config=FILE            # give a configuration file to ssh
tofa plan -no-color                   # show no color, with any command
tofa -chdir=DIR plan                  # go to a directory first, with any command
tofa completion SHELL                 # write the completion script of bash, zsh or fish
tofa version                          # show the version, and those of the providers; -json too
tofa -help                            # show the commands
tofa plan -help                       # show the options of a command, any of them
```

## Configuration

A configuration is made of the `.hcl` files of a directory. Hidden files and
subdirectories are ignored, unless a [module](#modules) names them, and the names of the files do not matter.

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
| `variable "NAME"` | `type`, `default`, `description`, `sensitive` and `validation` blocks, all optional | `var.NAME` |
| `locals` | any named values | `local.NAME` |
| `host "NAME"` | `connection` (`"ssh"`, the default, or `"local"`), `address` (required unless local), `user`, `port`, [`host_key`](#key-of-a-host), [`labels`](#some-of-the-hosts), [`depends_on` and `start_timeout`](#host-that-something-else-starts) and a `lifecycle` block with [`max_removed`](#hosts-that-leave) | `host.NAME` |
| `removed` | [what to do with a resource that is no longer declared](#objects-that-stay): `from` and `lifecycle` | |
| `resource "TYPE" "NAME"` | `host`, optionally `depends_on`, `privileged`, `rollback`, `create_only` and a [`lifecycle`](#arguments-that-change-by-themselves) block, and the arguments of the type | `TYPE.NAME` |
| `action "TYPE" "NAME"` | `host`, optionally `triggered_by`, `privileged` and `rollback`, and the arguments of the type | |
| `output "NAME"` | `value`, optionally `description`, `sensitive` and [`precondition`](#conditions) blocks | |
| `module "NAME"` | `source`, `version` for a [remote module](#remote-modules), optionally `depends_on`, and the variables of the module | `module.NAME` |
| `trust "REPOSITORY"` | `keys`: see [Remote modules](#remote-modules) | |
| `remote_state "NAME"` | `source`, `unit` or a `state` block: see [Outputs of another configuration](#outputs-of-another-configuration) | `remote_state.NAME` |
| `tunnel "NAME"` | `host`, `address`: see [Tunnels](#tunnels) | `tunnel.NAME`, in a `provider` block only |
| `state "s3"` | `bucket`, `path`, `region`, optionally `endpoint`: see [State in a bucket](#state-in-a-bucket) | |

`-var` gives a variable a value that replaces its default, for `validate`,
`plan`, `apply` and `destroy`; it can be repeated.
The environment variable `TOFA_VAR_NAME` does the same when the option is
not given. The value of a string is written as
is, and the values of the other types as in HCL: `-var 'ports=[80, 443]'`.
`-var-file=FILE` takes the values of a file, which has lines such as `ports = [80, 443]`, or JSON when its name
ends with `.json`.

Some files next to the configuration are read without being named. A variable gets the last value of this list:

1. its default;
2. the environment variable `TOFA_VAR_NAME`;
3. the file `tofa.tfvars`, then `tofa.tfvars.json`;
4. the files that end with `.auto.tfvars` or `.auto.tfvars.json`, in the order of their names;
5. `-var` and `-var-file`, in the order of the command line.

A value for a variable that is not declared is a warning in a file, and an error with `-var`.
`plan` and `apply` need a value for every variable that a resource uses. On a terminal, the commands that have the
option `-input` ask for those that have none.

A `validation` block refuses a value, with a message:

```hcl
variable "port" {
  type = number
  validation {
    condition     = var.port > 0 && var.port < 65536
    error_message = "A port is a number from 1 to 65535."
  }
}
```

The condition only refers to the variable. The value is not in the error, unless the
message has it: it may be a secret given by mistake. `can(regex("^[a-z]+$", var.name))` is
true when a text has a form, and `alltrue([for name in var.names : ...])` when
all the elements of a list are right.

An expression can call these functions: `alltrue`, `base64encode`, `can`, `cidrhost`, `coalesce`, `coalescelist`, `compact`, `concat`,
`contains`, `csvdecode`, `distinct`, `element`, `file` (the content of a text file, whose path starts from the directory of the
configuration, or of the module that calls it), `flatten`, `floor`, `format`, `join`, `jsondecode`, `jsonencode`, `keys`, `length`,
`lookup`, `lower`, `max`, `md5`, `merge`, `min`, `nonsensitive`, `one`, `range`, `regex`, `replace`, `slice`, `split`, `startswith`,
`strcontains`, `sum`, `templatefile`, `tolist`, `tomap`, `tonumber`, `toset`, `tostring`, `trimspace`, `try`, `upper` and
`values`.

`tofa console` tries expressions, with the values of the configuration and of the state. It
reads one on each line, and changes nothing:

```console
$ echo 'join(",", ["a", "b"])' | tofa console
"a,b"
```

A sensitive value is told and not shown, unless the expression calls `nonsensitive`. Without
a terminal, the first mistake ends it with the exit code 1. In a stack, it needs `-unit`.

`tofa metadata functions` describes them as JSON for an editor: the types of their
parameters and of their results, by name, in `function_signatures`, with the names of
`tofu metadata functions -json`.

| Example | Result |
| --- | --- |
| `try(local.site.port, 80)` | the first argument that has no error: 80 when the site has no port |
| `coalesce(var.name, "web")` | the first argument that is neither null, of any type, nor an empty text: both are skipped |
| `coalescelist(var.names, ["web"])` | the first list that is not empty |
| `compact(["a", "", null])` | `["a"]`, without the empty texts and the nulls |
| `distinct(["a", "b", "a"])` | `["a", "b"]`, each element once |
| `flatten([["a"], ["b", "c"]])` | `["a", "b", "c"]`, a single list |
| `slice(["a", "b", "c"], 0, 2)` | `["a", "b"]`, from the first index to the one before the second |
| `element(["a", "b", "c"], 3)` | `"a"`: past the end, it starts again; -1 is the last element |
| `one(var.names)` | the only element, or null when the list is empty; an error when it has several |
| `min(3, 5)`, `max(3, 5)`, `floor(4.9)`, `sum([1, 2])` | 3, 5, 4 and 3; `max(var.sizes...)` takes the numbers of a list |
| `cidrhost("10.8.0.0/24", 1)` | `"10.8.0.1"`, an address of a network by its number; -1 is the last one, and IPv6 works too |
| `startswith("web1", "web")` | true |
| `jsondecode(file("machines.json"))` | the value that a JSON text has: an object, a list, a text, a number, true, false or null |
| `csvdecode(file("machines.csv"))` | a list with an object for each line; the first line gives the names, and all the values are texts |
| `md5("hello world")` | `"5eb63bbbe01eeed093cb22bb8f5acdc3"`, the MD5 sum in hexadecimal; it does not protect a secret |
| `nonsensitive(var.name)` | the value, [no longer sensitive](#secrets) |

`templatefile("app.conf.tpl", { port = 8080 })` reads a text file and replaces
its expressions, such as `${port}` or `%{ for name in names }`. They only see
the given values.

A reference makes a declaration depend on another one; `depends_on` lists
the resources to depend on without using their values. The declarations can
be in any order, but they cannot depend on each other in a cycle.

`tofa validate` checks the syntax, the blocks, the references and the
values, and shows the file and the line of each error. It reaches no host and
does not require the variables to have a value.

The commands work on the configuration of the working directory. `-chdir=DIR`, before the
name of the command, goes to another directory before anything else, as with `tofu`: the
other paths of the command line start from it. Only `validate` and `fmt` take paths.

`tofa COMMAND -help` tells the options of a command, and its
[manual page](#manual-pages) a little more.

Every command exits with 0 when it succeeds, and 1 when it fails or when the
command line is wrong, as `tofu` does. Only [`plan -detailed-exitcode`](#changes-in-the-exit-code)
exits with 2, and `fmt` has the codes that [it tells](#format-of-the-files).

### Format of the files

`tofa fmt` writes the `.hcl` and `.tfvars` files of a directory and of its `tests` directory in
the canonical format: the indentation, the spaces and the alignment of the `=`.
It lists the files that it changes, unless `-list=false` is given, and does not write the others.

```bash
tofa fmt                      # the files of the current directory
tofa fmt -recursive          # those of its subdirectories too
tofa fmt main.hcl ./modules/motd   # these files and directories
tofa fmt -diff -write=false  # show what would change, without writing
tofa fmt -check              # list the files to format, and exit with 3 if there is one
tofa fmt - <main.hcl          # from the standard input to the standard output
```

- Only the spaces between the words of the language change, never the texts, the
  comments or the line breaks. `"${var.name}"` stays as it is, although it means
  the same as `var.name`. A byte order mark at the start of a file is removed.
- It only reads the syntax: it needs no value and no key, starts no provider and
  reaches no machine. A file with an error is left as it is, the error is shown,
  and the other files are still formatted. The command then exits with 2.
- A module or a unit in another directory is formatted when this directory is
  given, or with `-recursive` when it is a subdirectory.
- `-recursive` does not follow the links to directories. The hidden files and
  directories, such as `.tofa.lock.hcl`, the templates and the cache of the
  remote modules are never changed.

### Loops

`for_each` declares a `host`, a `resource`, an `action` or a `module` once for each element
of a map or of a set of strings, and `count` a number of times:

```hcl
variable "web" {
  default = {
    web1 = "10.0.0.11"
    web2 = "10.0.0.12"
  }
}

host "web" {
  for_each = var.web
  address  = each.value
}

resource "file" "name" {
  for_each = var.web
  host     = host.web[each.key]
  path     = "/etc/web-name"
  content  = "${each.key}\n"
}

resource "file" "part" {
  count   = 3
  host    = host.web["web1"]
  path    = "/etc/part-${count.index}"
  content = ""
}
```

- The addresses are `file.name["web1"]` and `file.part[0]`. In a shell, quote
  them: `tofa state rm 'file.name["web1"]'`.
- An instance only waits for the ones it names: `file.name["web1"]` in
  `depends_on` or `triggered_by` is one instance, `file.name` is all of them.
- With `count`, removing an element from the middle of a list moves the next
  ones. Prefer `for_each` when the elements have a name.
- The keys and the count cannot be sensitive.
- A block that becomes a loop, or that is renamed, keeps what it manages: only
  the state changes.

### Files

`file` manages a regular file:

| Argument | Meaning |
| --- | --- |
| `path` | absolute path; its directory must exist |
| `content` | content of the file |
| `mode` | permissions in octal, `"0644"` by default, `"0600"` when the content is sensitive |
| `owner`, `group` | names of the user and of the group it belongs to |
| `validate` | command that accepts or refuses the new file, with `%s` in place of its path |

With `validate = "sshd -t -f %s"`, the new content is written next to the file
and only replaces it when the command succeeds.

Without `owner` or `group`, an existing file keeps its own. A symbolic link or a directory
at that path is an error.

### Directories and links

`directory` manages a directory, without what it holds, and `symlink` a
symbolic link:

| Type | Arguments |
| --- | --- |
| `directory` | `path`, `mode` (`"0755"` by default), `owner`, `group` |
| `symlink` | `path`, `target` |

The parent directory must exist. A directory that is no longer declared is
removed when tofa made it and it is empty: with something in it, `apply`
stops with an error and keeps it.

A `file`, a `directory`, a `symlink`, a [`download` or an `archive`](#downloads-and-archives)
whose path goes through a directory that someone else than root can change, such as the
home of an account, stays in that directory: a symbolic link that leads out of it is an
error, so that its owner cannot have root write elsewhere. Above such a directory, the
links are followed. So it is for the `source` of an `archive` and for the home of the user
of an [`authorized_key`](#ssh-keys). A [`mount`](#mounts) refuses any link in such a
directory.

### Downloads and archives

`download` manages a file that the machine gets from a server, and `archive` a
directory extracted from an archive of the machine:

```hcl
resource "download" "tool" {
  host   = host.web
  path   = "/opt/tool.tar.gz"
  url    = "https://example.com/tool-1.2.tar.gz"
  sha256 = var.tool_sha256
}

resource "archive" "tool" {
  host   = host.web
  path   = "/opt/tool"
  source = download.tool.path
  sha256 = download.tool.sha256
  strip  = 1
}
```

| Type | Arguments |
| --- | --- |
| `download` | `path`, `url`, `sha256`, `mode` (`"0644"` by default), `owner`, `group` |
| `archive` | `path`, `source`, `sha256`, `strip` (number of leading directories to leave out) |

A file whose sum is not `sha256` is never put in place. The machine downloads
it with its own `curl` or `wget`.

`url` can also be a repository of an OCI registry, such as
`oci://ghcr.io/owner/name` or `oci://registry-1.docker.io/library/busybox`. It has no
tag: `sha256` names the file in the repository, which is one of its blobs, such as
a file pushed with `oras push`.

- Only what is public can be downloaded. When the registry asks for a token, the machine
  gets an anonymous one: no password nor token of yours is used, and the
  configuration of its `curl` is not read.
- The machine needs `curl`: `wget` would show the token to the other users of the
  machine, or send it to the server that keeps the files.
- Everything goes over https, except with a registry of the machine itself, such as
  `oci://localhost:5000/name`, which is reached over http.

An archive is a `.tar`, a `.tar.gz`, a `.tgz` or a `.zip`. It is copied next to the
directory while it is extracted, so that what was checked is what is extracted. Another `sha256`
replaces the whole directory, with what was added to it: keep data elsewhere.
Changes made by hand inside are not seen, and a directory that does not come
from an archive is refused.

### SSH keys

`authorized_key` lets a user open a session with a public key. The other keys
of the user are left as they are:

```hcl
resource "authorized_key" "laptop" {
  host       = host.web
  privileged = true
  user       = "app"
  key        = "ssh-ed25519 AAAA... laptop"
  options    = "no-pty"
}
```

`options` is optional. The key goes in `.ssh/authorized_keys`, in the home of
the user, and is removed when it is no longer declared.

### Packages

`package` manages a package of the distribution, with its own package manager.
It needs `privileged = true` to change something.

| Distributions | Package manager | `version` |
| --- | --- | --- |
| Debian, Ubuntu and derivatives | `apt-get` | any one of the repositories |
| Red Hat Enterprise Linux, CentOS Stream, Fedora and derivatives | `dnf` | any one of the repositories, with its release: `2.1.0-8.el10` |
| Arch Linux and derivatives | `pacman` | only the current one |

| Argument | Meaning |
| --- | --- |
| `name` | name of the package |
| `version` | exact version; any version when it is not set |
| `purge_on_delete` | whether to [purge](#purge) it once it is no longer declared, `false` by default |

- A change that would remove another package is refused, and so is the name of
  a group or of what another package provides.
- On Arch Linux, tofa never updates the lists of packages, as installing
  from new lists without upgrading the machine can break it. When they are too
  old, the installation fails: run `pacman -Syu`.
- An installation that was interrupted, as by a power cut, is a package that is not
  installed: the next `apply` ends it. On Debian, any installation also ends what
  `dpkg` was doing when it was stopped, whatever the package.
  With `dnf` and `pacman`, tofa notes each installation in `/var/lib/tofa/packages` until
  all of it is on the disk, as they take a package for installed before its scripts have
  run, or even half unpacked. `apply` installs again what the interrupted one brought, and
  its scripts run again. An installation that was not started by tofa is not noted.
- On Arch Linux, `apply` removes the lock that its interrupted installation left, once
  no process of the machine has it open. Otherwise, it stays and the error tells it.
- A package that was already installed when it was first applied is never
  removed.
- The packages that an installation adds are followed with the one that was
  asked, and removed with it once the package manager tells that nothing needs
  them. When another package still does, a package that tofa manages on
  the same machine takes charge of them. Those that were already there stay.
- The configuration files of a removed package stay on Debian; elsewhere, those
  that were changed are kept under another name. A [purge](#purge) deletes them.
- The plan shows the files of the package that changed since the last `apply`,
  with their SHA-256 sums, or its new version. Nothing is repaired: `apply`
  only records them. The files managed by a `file` resource are left out.
  The packages that came with it are watched in the same way.

#### Purge

With `purge_on_delete = true`, the removal of a package also deletes its
configuration files:

```hcl
resource "package" "nginx" {
  host            = host.web1
  name            = "nginx"
  privileged      = true
  purge_on_delete = true
}
```

| Package manager | What a purge does |
| --- | --- |
| `apt-get` | `apt-get purge`: the configuration files, the answers given to debconf and what the scripts of the package delete |
| `dnf` | dnf has no purge: tofa deletes the `.rpmsave` files that this removal makes of the configuration files that were changed |
| `pacman` | `pacman --remove --nosave`: the removal makes no `.pacsave` file |

- **On Debian, the scripts of a package can also delete its data, such as the
  databases of a server, and tofa cannot tell it before.** Nothing brings them back.
- The packages that came with the package and that nothing needs any more are purged
  too: the configuration is often in one of them. One that another package takes charge of
  later goes as the `purge_on_delete` of this other package tells.
- The option is kept in the state. Set it and run `apply`, which only changes
  the state, before you remove the block or run `destroy`. The plan tells which packages
  "will be purged".
- Another version never purges. Neither does another `name` on the same
  host, as the new package may use the same files: the plan tells it.
- A package that was already installed when it was first applied is never removed, and so
  never purged. When someone else removed the package, nothing is purged: its
  configuration files may still be there, and `apt-get purge` deletes them.
- A `file` in a directory that the purge deletes goes with it. If it is still declared,
  the next `apply` creates it again.

### Users and groups

`group` and `user` manage the accounts of the machine. Both need
`privileged = true` to change something:

```hcl
resource "user" "app" {
  host       = host.web
  privileged = true
  name       = "app"
  system     = true
  groups     = ["adm"]
  home       = "/srv/app"
  shell      = "/usr/sbin/nologin"
}
```

| Type | Arguments |
| --- | --- |
| `group` | `name`, `gid`, `system` |
| `user` | `name`, `uid`, `group` (the main one), `groups` (all the others), `home`, `shell`, `comment`, `system`, `create_home` |

What is not declared is left as it is. `system` and `create_home` only matter
when the account is made: a home is made by default, except for a system user.
A user has no password. An account that is no longer declared is removed when
tofa made it, and its home stays.

### Package repositories

`package_repository` adds a source of packages to apt or to dnf, with the key
that signs them:

```hcl
resource "package_repository" "tool" {
  host       = host.web
  privileged = true
  name       = "tool"
  url        = "https://example.com/debian"
  suites     = ["stable"]
  components = ["main"]
  key        = file("tool.asc")
}
```

`suites` is required for apt, `components` is optional, and dnf has neither.
The key is a PGP key in text form. Packages from the repository need
`depends_on` to be installed after it. With pacman, it is refused.

### Services

`service` manages a unit of systemd. It needs `privileged = true` to change
something. What is not declared is left as it is.

| Argument | Meaning |
| --- | --- |
| `name` | name of the unit |
| `running` | whether it runs now |
| `enabled` | whether it starts with the machine |
| `stop_on_delete` | whether to stop and disable it once it is no longer declared, `false` by default |

A service belongs to its package: once it is no longer declared, it is left as it is.
When its unit is a `file` that is also managed, use `stop_on_delete = true`:
otherwise it would go on without its file. To reload one when a file changes, use an action.

### Commands

`command` does what no other type does, once:

```hcl
resource "command" "key" {
  host    = host.web
  creates = "/srv/app/key"
  create  = "openssl rand -hex 32 > /srv/app/key"
  delete  = "rm /srv/app/key"
}
```

| Argument | Meaning |
| --- | --- |
| `create` | command to run |
| `creates` | path that exists once it is done |
| `unless` | command that succeeds once it is done, in place of `creates` |
| `delete` | command that undoes it when it is no longer declared |

`plan` runs `unless` to know whether there is something to do: it must change
nothing and last less than 30 seconds. Changing `create` does not run it again.

When `unless` cannot tell, such as when the service that it asks is stopped, it exits
with 75: any other failure means that there is something to do.

```hcl
resource "command" "namespace" {
  host       = host.web
  unless     = "kubectl get --raw /readyz >/dev/null || exit 75; kubectl get namespace web"
  create     = "kubectl create namespace web"
  depends_on = [service.k3s]
}
```

If something that the command depends on changes, `apply` runs `unless` again
after it, and `create` only when it is needed. Otherwise, `plan` stops with the error.

Without `delete`, a command that is no longer declared is only forgotten. To
run a command each time something changes, use an action.

### Conditions

`check` waits until a command succeeds, for `timeout` seconds, 60 by default:

```hcl
resource "check" "web" {
  host       = host.web
  command    = "curl -fs http://localhost/ > /dev/null"
  depends_on = [service.nginx]
}
```

`apply` stops there when it does not, and what depends on it is not changed.
The command must change nothing: `plan` runs it too, and has nothing to show
when it succeeds. To check a machine after any of its changes, and before the
next machines are changed, use a [health check](#health-checks).

### Scheduled commands

`cron` runs a command at some times, with a file in `/etc/cron.d`:

| Argument | Meaning |
| --- | --- |
| `name` | name of the file: letters, digits, `-` and `_` |
| `schedule` | five fields, as in `"0 3 * * *"`, or a word such as `"@daily"` |
| `command` | command to run, on one line |
| `user` | user that runs it, `"root"` by default |

The machine needs cron, which some distributions do not install.

### Mounts

`mount` mounts a file system, now and when the machine starts:

```hcl
resource "mount" "data" {
  host       = host.web
  privileged = true
  path       = "/srv/data"
  source     = "/dev/vdb1"
  type       = "ext4"
  options    = "noatime,nofail"
}
```

The directory must exist. A change unmounts the file system and mounts it
again. When it cannot be mounted, `/etc/fstab` is put back as it was. Nothing
is formatted.

Once mounted, the file system decides the owner and the mode that a `directory`
of the same path has. For a `tmpfs`, set them in `options`, as in `mode=0755`.

### Disks

`disk` prepares a whole disk for the installation of a system: a GPT table that starts in
BIOS and in UEFI, and its file systems.

> **Warning**: this type destroys what the disk holds, for good. It is only for a machine that
> runs the live system of the installation, never for a machine that is in service.

```hcl
resource "disk" "system" {
  host   = host.web1
  device = "/dev/disk/by-id/nvme-Samsung_SSD_980_S64DNX0R"
}
```

| Argument | Meaning |
| --- | --- |
| `device` | name of the disk, directly in `/dev/disk/by-id` or in `/dev/disk/by-path` |
| `erase` | fingerprint of the content to erase, when the disk is not empty |
| `esp_size` | size of the EFI partition, `512M` by default and at least `260M` |
| `root_size` | size of the partition of the system, as in `40G`. The rest is then a partition for the data. By default, the system has all of it |

The user of the host is `root`, or the resource has `privileged = true`. The partitions are named
`tofa-bios`, `tofa-esp` (FAT32), `tofa-root` and `tofa-data` (ext4). Nothing is installed on them.

`plan` stops, and so does `apply`, when:

- the name is not a stable one, or not the one of a whole disk;
- the machine does not run the live system. It is recognised by its root, an image from its medium
  under a layer in memory, and by `/run/tofa-live`;
- the disk is mounted, used as swap, read-only, or held by LVM, RAID or encryption, whatever `erase` is. The
  medium of the live system is mounted, so it is never prepared;
- the disk is not empty, and `erase` is not the fingerprint of what it holds.

No option changes this: neither `-auto-approve` nor a [saved plan](#saved-plan).

#### Disk that is not empty

The error tells what the disk holds and gives its fingerprint:

```text
/dev/disk/by-id/nvme-Samsung_SSD_980_S64DNX0R is refused: it is not empty (10G, ext4 "photos").
To erase it for good, set erase = "7e4bf49cee1ef5d8d1d1a345fe4cd89c", which only holds for this content.
```

With this value, the plan tells what is lost:

```text
disk.system on web1: update
  ERASES /dev/disk/by-id/nvme-Samsung_SSD_980_S64DNX0R (10G, ext4 "photos")
  prepared: false -> true
  erase: 7e4bf49cee1ef5d8d1d1a345fe4cd89c
  esp_size: 512M

Plan: 1 to update, and ERASES what these hold: disk.system.
```

- The fingerprint only fits this content, on this disk and under this name. It no longer does once the
  content changes, so it is worth nothing after the installation: remove it then, which only
  changes the state.
- `apply` reads the disk again just before it writes, while the kernel lets nothing else mount
  it or use it. What was not in the plan is never erased.
- `prevent_destroy = true` also refuses to erase a disk. `create_only` and `rollback` are not possible.
- The members of a volume group or of an array that is stopped are a content like any other: the plan shows
  `LVM2_member` or `linux_raid_member`. Erasing one may lose what the others hold.

**The disk is not read as a whole.** An empty disk has no partition, no known signature, and only zeros in what
is read: its first and last 16 MiB, 2048 samples of 64 KiB at the same distance from each other, and the
places where ext4 and btrfs keep a copy of their first block. Data without a break that is longer than 1/2048 of the
disk, 500 MiB for 1 TB, is always found. Smaller data in the middle of a disk without a table can be missed: such a disk
is then taken for an empty one. In the same way, a change outside of what is read does not
change the fingerprint. This takes less than a second on a fast disk, and about 20 seconds each time on a hard disk
that does 120 readings per second; `apply` does it three times.

#### Once it is prepared

- The state keeps the identifiers of the table, of the partitions and of the file systems: `table_uuid`,
  `bios_partuuid`, `esp_partuuid`, `esp_uuid`, `root_partuuid`, `root_uuid`, `data_partuuid` and `data_uuid`. The disk is
  recognised by them, not by its labels.
- The plan of the installed system only reads the disk. It tells when an identifier is not the same, and
  `apply` then changes the state only. With another table, it is not the same disk: the plan stops, until
  `tofa state rm`.
- Another `esp_size` or `root_size` changes nothing on a disk that is prepared.
- Removing the resource, or `destroy`, leaves the disk as it is.
- If the preparation is interrupted, or if its result does not reach the state, the disk is not recognised. The next
  plan refuses it, with a new fingerprint, unless it is empty.
- To prepare again a disk that the state has, start the live system, use `tofa state rm`, then set `erase`.

### Installation of a system

`system` installs Debian 13 (trixie) on a disk that [`disk`](#disks) prepares, from the live system, on
an amd64 machine:

```hcl
host "web1" {
  address  = "10.0.0.11"
  user     = "root"
  host_key = "SHA256:PhMQDKrTjWAF6hCqWYzCXqUfWMXjUHGCPzOAQbcQdpM" # shown by the live system
}

resource "disk" "system" {
  host   = host.web1
  device = "/dev/disk/by-id/nvme-Samsung_SSD_980_S64DNX0R"
}

resource "system" "debian" {
  host            = host.web1
  disk            = disk.system.device
  hostname        = "web1.example.org"
  authorized_keys = ["ssh-ed25519 AAAA... laptop"]
}
```

| Argument | Meaning |
| --- | --- |
| `disk` | the disk: a reference to a `disk` of the same host |
| `hostname` | name of the machine |
| `authorized_keys` | public keys that let `root` in over SSH. One of them is accepted by the live system: whoever installs the machine can still enter it |
| `mirror` | mirror of Debian, `http://deb.debian.org/debian` by default |
| `security_mirror` | mirror of its security updates, `http://security.debian.org/debian-security` by default |
| `restart_timeout` | seconds to wait for the installed system after the restart, 900 by default |

The user of the host is `root`, or the resource has `privileged = true`. The machine downloads about 230 MB, and
the installation takes one to a few minutes. Nothing tells its progress.

- It starts with UEFI, with or without Secure Boot, and with BIOS, whichever started the live system. With UEFI, the
  firmware gets an entry `debian`, which comes first unless the firmware forces another order.
- It has the kernel, GRUB, an SSH server, the security updates of the day, and the packages `firmware-*` that the
  live system has. `/etc/fstab` names the file systems by UUID. Nothing mounts the partition `tofa-data`: use
  [`mount`](#mounts), with `source = "PARTLABEL=tofa-data"`.
- Its network is the one of the live system: DHCP, or the fixed address that was given to it. The files are in
  `/etc/systemd/network`. The console of the kernel is the same too.
- No password is set, not even for `root`: nobody logs in on the console, and SSH only accepts keys.
- The signatures of the packages are checked with the keys of Debian that the live system has, whatever the mirror is.
  No option disables this.

These arguments are only read by the installation. Another value then only changes the state: **a key that is
removed from `authorized_keys` still opens the machine**. Use [`hostname`](#name-of-the-machine),
[`authorized_key`](#ssh-keys) and [`file`](#files) on the installed system.

#### From a blank machine to a configured one

One `tofa apply` prepares the disk, installs the system, restarts the machine, then applies the other resources
of the host:

1. Start the machine on the medium of the live system. Its console shows an address and the fingerprint of its SSH key.
2. Put both in the `host`, and declare `disk`, `system` and all that the machine is to have.
3. Run `tofa apply`.

```console
$ tofa apply
...
system.debian on web1: create
  installed, then THE MACHINE RESTARTS to run it: the rest of this host is applied after that
...
package.nginx on web1: create
  once system.debian runs, whatever it brings there: that is overwritten
  name: nginx

Plan: 3 to create, and RESTARTS web1.
```

- Nothing else is ever applied to the live system: the plan does not look there for the other resources of the host, and the
  machine itself refuses them. So the plan cannot tell which files Debian brings: the apply replaces those that
  are declared, but only on a system that it has just installed.
- Only a `disk` of the same host can come before a `system`. What comes from another host can.
- The other resources wait for the system without `depends_on`, and so does a provider that goes through a
  [tunnel](#tunnels) to this host. A [provider that runs on it](#providers-on-a-machine) is refused until the system runs.
- The medium can stay in the machine when the firmware starts the disk first: with UEFI, when it keeps the entry
  `debian` first. With BIOS, put the disk before the medium in the boot order: a blank disk is skipped.

#### Without anybody in front of the machine

What starts the machine can be in the configuration too, before its host. Most servers have a controller
(BMC) that speaks Redfish: it takes a medium over HTTP, starts from it once, and turns the power on.
Here a script of yours, `redfish.sh`, asks it with `curl`, and another one reads the console:

```hcl
host "me" { connection = "local" }

resource "file" "start" {
  host    = host.me
  path    = "/srv/install/web1.started"
  content = "1\n"
}

action "command" "start" {
  host         = host.me
  command      = "/srv/install/redfish.sh start web1"
  triggered_by = [file.start]
}

data "external" "console" {
  program    = ["/srv/install/console.sh", "web1"] # prints {"host_key": "SHA256:..."}
  depends_on = [action.command.start]
}

host "web1" {
  address    = "10.0.0.11"
  user       = "root"
  host_key   = data.external.console.result.host_key
  depends_on = [action.command.start]
}
```

`tofa apply` then starts the machine, waits until it answers, installs it, restarts it and configures it. The
plan shows all of it, but it has not seen the machine: the apply stops before it erases a disk that is not blank.
Plan again to see what the disk holds, since the machine is then on.

- **The key must come from the machine by a way that you trust**, never from the address itself. The best one is its
  console, that many controllers give: nothing is secret then. The other one is to choose the key and to put it on
  the medium, when the live system accepts one: whoever reads this medium can take the place of the machine until it is
  installed, and no longer after that.
- An action is done once, and again when what triggers it changes: the machine then starts on the medium again. tofa
  installs nothing over its system, and refuses the live one.
- Start from the medium **once** (`BootSourceOverrideEnabled = "Once"`): otherwise the machine comes back to it
  after the installation.
- Give the password of the controller to the script by a file that only you can read: the plan shows the command.

#### Key of the installed system

The installation makes a new SSH key for the machine. tofa reads its fingerprint over the connection to the live
system, whose key was checked, and keeps it in the state before the restart. After it, this key is
the only one that tofa accepts. **Nothing is to be copied**: `host_key` can stay the one of the live system, and the
next plan is empty. When `host_key` has another key than the one that the host had during the installation, this one counts.

After the restart, `apply` stops with an error in these cases, and the installation is kept. Once the machine is
repaired, `apply` goes on from there:

| What happens | What to do |
| --- | --- |
| the machine shows another key: it started on its medium again, in a loop when the firmware prefers it, or another machine answers | remove the medium or put the disk first, then restart the machine |
| it shows the same key as before: it did not restart, or came back on the live system | look at its console, then restart it without the medium |
| it does not answer within `restart_timeout` | look at its console: it may be slow, have another address, or not start from its disk |

`Ctrl-C` ends the wait, and a crash loses nothing: when the installed system is not running yet, the next `apply` restarts
the machine or finds it restarted. It then stops before it replaces a file that Debian brought, so that a new plan shows it.

**When the live system answers later at this address, everything is refused**: nothing is installed again by itself. Remove the
medium and restart the machine. To install it again, put the new fingerprint in `host_key`, use `tofa state rm`
for the `system` and the `disk`, then set `erase`.

#### Installation and options of apply

| With | What happens |
| --- | --- |
| a [saved plan](#saved-plan) | it can install and restart the machine. It is refused once the state or the machine is no longer the same |
| `-auto-approve` | nothing is asked, not even before the restart |
| `-wave` | a machine is in one wave from its disk to its health checks. When its restart fails, it stays unfinished and comes first in the next apply |
| `-host`, `-label` | the other machines are neither installed nor restarted |
| `-parallelism` | a machine that restarts keeps its place while tofa waits for it |
| `prevent_destroy` | it does not prevent an installation, which deletes nothing that the state has |
| a [stack](#stacks) | put the `disk`, the `system` and the rest of the host in one unit. Another unit has its own state: it needs the key of the installed system in `host_key` |

#### Plan of a system

- `plan` stops, and so does `apply`, when the partitions are not those that `disk` made and that the state has, when the disk is in
  use, or when the partition of the system holds something that no installation made there. Nothing is ever formatted.
- An installation that was interrupted is not taken for a system: the next `apply` starts it again on the same
  partitions. It goes on by itself when only the connection was lost: until it ends, `plan` and `apply` tell that
  it is still going on. The next `apply` then adopts the system, if it was asked for with the same arguments.
- Nothing is installed over a finished system.
- The installed system is recognised by an identifier, in the state and in its file `/etc/tofa/system.json`. When its SSH key or the
  UUID of its root changes, the plan tells it, and `apply` changes the state only. With another
  identifier, or on another disk, the plan stops, until `tofa state rm`.
- Removing the resource, or `destroy`, leaves the system as it is. tofa then forgets its key: the plan shows the one to put
  in `host_key`.

### Name of the machine

`hostname` sets the name of the machine, given by `name`. It does not change
`/etc/hosts`. A machine keeps its name when it is no longer declared.

### Kernel parameters

`sysctl` sets a parameter of the kernel, now and when the machine starts:

```hcl
resource "sysctl" "forward" {
  host       = host.web
  privileged = true
  name       = "net.ipv4.ip_forward"
  value      = 1
}
```

`plan` compares the value that the kernel uses, not only the file. A parameter
that is no longer declared keeps its value until the machine restarts.

### Firewall

`nftables` manages a whole table of nftables, and leaves the other ones as they
are. The machine needs the package `nftables` and systemd:

```hcl
resource "nftables" "filter" {
  host       = host.web
  privileged = true
  table      = "inet filter"
  rules      = <<-EOT
    chain input {
      type filter hook input priority 0; policy drop;
      ct state established,related accept
      iif lo accept
      tcp dport { 22, 80 } accept
    }
  EOT
}
```

The rules are checked, then replace the table at once. They are loaded again
when the machine starts, before the network. When the loaded table is not the
one that was applied, `plan` shows it as `nft` writes it, with the elements of its
sets. When rules fill a set, tell what the traffic changes with
[`ignore_matches`](#parts-of-a-text-that-change-by-themselves): without it, each new
element is a difference, and one that comes just after the load makes the `apply` fail.

With `rollback`, rules that close the port of SSH are undone.

### Order

A resource is handled after those it refers to and those in its `depends_on`.
A file or a service that a package brings needs `depends_on` on this package:

```hcl
resource "package" "nginx" {
  host       = host.web1
  name       = "nginx"
  privileged = true
}

resource "service" "nginx" {
  host       = host.web1
  name       = "nginx"
  running    = true
  enabled    = true
  privileged = true
  depends_on = [package.nginx]
}
```

### Objects that change by themselves

With `create_only = true`, tofa creates an object that is absent and leaves
the one that exists as it is, whatever is declared or found: neither is a change.
Use it for what another program then keeps up to date.

```hcl
resource "file" "settings" {
  host        = host.web1
  path        = "/var/lib/app/settings.json"
  content     = "{}"
  create_only = true
}
```

The object is still deleted once it is no longer declared, and replaced when it is
declared elsewhere.

### Arguments that change by themselves

`ignore_changes` does the same for some arguments only, with the meaning that it
has in Terraform and OpenTofu. Their declared values are used to create the object.
Then neither a change of these values nor one of the object itself is a change to
make, and no action runs for it. The other arguments are still managed:

```hcl
resource "file" "settings" {
  host    = host.web1
  path    = "/var/lib/app/settings.json"
  content = "{}"
  mode    = "0640"
  lifecycle {
    ignore_changes = [content]
  }
}
```

Here a new `mode` is applied, and the content that is on the machine stays.

- The list has names of arguments, without quotes, and no variable.
  `ignore_changes = all` ignores every argument.
- An object that exists before its first `apply` keeps what is ignored. One that is
  gone, or that is replaced, is created again with the declared values.
- For a resource of a machine, the arguments that tell which object it is, such as
  the `path` of a file, are refused in the list, and `all` does not ignore them. To
  ignore the `version` of a package also ignores those of the packages that came with it.
- For a resource of a [provider](#providers), a part can be ignored alone, such as
  `tags["Name"]` or `rule[0].port`, but not an element of a set. The provider
  still checks the declared values.
- The plan does not show what changed in an ignored argument. The next `apply`
  records it in the state. Once an argument is no longer ignored, the plan shows
  its difference with what is declared.
- A reference to an ignored argument gives the declared value for a resource of a
  machine, which is not read yet at that time, and the value of the object for a
  resource of a provider.
- To ignore only a part of a text, see
  [`ignore_matches`](#parts-of-a-text-that-change-by-themselves).

### Parts of a text that change by themselves

`ignore_matches` ignores parts of an argument only. It gives to the name of an
argument a list of regular expressions: what they match is erased from both texts
before they are compared, and the rest is still managed. It is a setting of tofa,
which Terraform and OpenTofu do not have. For a file that another program dates:

```hcl
resource "file" "motd" {
  host    = host.web1
  path    = "/etc/motd"
  content = "Welcome.\n# updated never\n"
  lifecycle {
    ignore_matches = {
      content = ["# updated .*"]
    }
  }
}
```

A new date is no change, and no action runs for it. Another first line is one,
whether it is declared or written on the machine.

It also suits a firewall that limits connections. The kernel fills its sets with the
addresses that it sees, and `nft` shows them, with their number in its recent
versions:

```hcl
resource "nftables" "limit" {
  host       = host.web
  privileged = true
  table      = "inet limit"
  rules      = <<-EOT
    set callers {
      type ipv4_addr
      size 65535
      flags dynamic,timeout
      timeout 60s
    }
    chain input {
      type filter hook input priority -1; policy accept;
      tcp dport 22 ct state new update @callers { ip saddr limit rate over 5/second } drop
    }
  EOT
  lifecycle {
    ignore_matches = {
      rules = ["\\s+# count [0-9]+", "\\s+elements = \\{[^}]*\\}"]
    }
  }
}
```

The traffic is then no change, but a rule that is added to the configuration is applied,
and one that is added by hand is shown. `ignore_changes = [rules]` would hide both.

- The expressions have the [syntax RE2](https://github.com/google/re2/wiki/Syntax) and
  no variable. Between quotes, `\` is written `\\`. They are used one after the other,
  each one on what the former ones left.
- **An expression that matches too much hides real changes**, in the configuration as on
  the machine. In the example, the elements of every set of the table are ignored: a port
  added to a set of ports that is declared with `elements` is not applied. Put such a set
  in another table, or its values in the rules. Match as little as possible, and try a
  change with `plan`.
- A text that only differs in what is ignored stays as it is on the machine, also when
  another argument changes. When the rest differs, the plan shows the whole text, and the
  whole declared one is written: a table is loaded again with empty sets.
- For a resource of a machine, the arguments are the texts that are read there: `content`
  of a file, `rules` of `nftables`, `key` and `url` of a `package_repository`, `command` of
  a `cron`, `target` of a `symlink`, `value` of a `sysctl`, `source` and `options` of a
  `mount`, `options` of an `authorized_key`, `comment` of a `user` and `name` of a
  `hostname`. For a resource of a [provider](#providers), they are its attributes that are
  strings, but not those inside of another one or of a block.
- An argument is in `ignore_changes` or in `ignore_matches`, not in both.
- The next `apply` records what is on the machine in the state, with the expressions: they
  are also used to remove the object once it is no longer declared.

### Protected objects

`prevent_destroy` refuses a plan that would delete the object, with the meaning that it
has in Terraform and OpenTofu:

```hcl
resource "directory" "data" {
  host = host.web1
  path = "/srv/data"
  lifecycle {
    prevent_destroy = true
  }
}
```

- `plan`, `apply` and `destroy` stop there, before any change: when the object would be
  replaced, when `count` or `for_each` no longer has it, or when its module is no
  longer called as many times.
- A resource of a machine is only deleted and made again when it moves: when its host, or the argument
  that tells which object it is, such as the `path` of a file, changes. A change in place is no
  removal, even if it writes another content.
- **Without its block, the object is no longer protected**: the setting is read in the
  configuration, not in the state. Removing the whole resource from the files deletes
  the object, as in Terraform.
- `tofa state rm` still works, and leaves the object as it is.
- It is `true` or `false`, without any variable.

### Created before the former one is deleted

A replacement deletes the object, then makes the new one. `create_before_destroy` does it the other
way round:

```hcl
resource "directory" "release" {
  host = host.web1
  path = "/srv/app-${var.release}"
  lifecycle {
    create_before_destroy = true
  }
}
```

- The former object is deleted at the end: once all that depends on the resource is changed, and the
  actions are done. If something fails before, it stays, and the next plan deletes it.
- What the resource depends on is also created first when it is replaced in the same
  plan, and the plan tells why. Otherwise it would be deleted while the former object needs it.
- The plan shows this removal on its own, for `directory.release (former object)`. The state has the
  former object under this address until it is deleted, and
  `tofa state rm "directory.release (former object)"` leaves it as it is.
- A resource of a machine is only replaced when it moves, to another path or to another host
  for example. The new object cannot be inside the former one, and `replace_triggered_by`, which makes
  it again in the same place, cannot be there too.
- Both objects exist for a moment: for a provider, their names must not conflict.
- It is `true` or `false`, without any variable.

### Objects that stay

With `destroy = false`, `tofa` stops managing the object instead of deleting it. The plan
says `forget`:

```hcl
resource "file" "key" {
  host    = host.web1
  path    = "/etc/app/license.key"
  content = var.license
  lifecycle {
    destroy = false
  }
}
```

- It counts when the resource is no longer declared, when `count` or `for_each` no longer
  has it, and for `destroy`. When the object is replaced, the new one is made and the
  former one is left as it is.
- The next `apply` records the setting in the state, even if nothing else changes. The
  object is then also left when the whole block is removed from the files, as with
  OpenTofu.
- Nothing remembers an object that was left: delete it yourself, or declare it again.
- The actions that follow a removal, with `on_delete`, are not done.
- It is `true` or `false`, without any variable. `true` is the default.

A `removed` block tells the same once the resource is out of the files:

```hcl
removed {
  from = file.key
  lifecycle {
    destroy = false
  }
}
```

- `tofa destroy` and `tofa apply -destroy` do not delete what `destroy = false` spares: they end with
  an error that names it, as nothing manages it any more. `-suppress-forget-errors` accepts it.
- `from` is the address of a resource or of a module, such as `module.web` or
  `module.web.file.key`, without any key: it counts for all the instances. In a module,
  it names what this module declared.
- What it names cannot be declared any more.
- `lifecycle` only has `destroy`, which is required. With `true`, the objects are deleted, even
  those that the state spares.
- Once it is applied, the block has no effect and can go.

### Replaced with another resource

`replace_triggered_by` deletes the object and makes it again when something else changes:

```hcl
resource "file" "cache" {
  host    = host.web1
  path    = "/var/lib/app/cache.json"
  content = "{}"
  lifecycle {
    replace_triggered_by = [file.settings.content]
  }
}
```

- The list names resources (`file.settings`), instances (`file.settings["a"]`,
  `file.settings[each.key]`, `file.settings[count.index]`) or their arguments
  (`file.settings.content`). A variable, a local value, a data source or a module cannot be there.
- A resource, or an instance, counts when it is created, updated or replaced; an argument
  counts when its value changes, or may change, and when its object is created or replaced.
- What the list names is a dependency: it is changed first.
- The plan says `replace`, and tells for which change. The new object has all that is declared, even
  what `ignore_changes` ignores.
- The object must be one that `tofa` can delete: not a `check`, a `command` without `delete`,
  or a package that was there before.
- A resource of a provider can only name others of a provider: its change is planned
  before the machines are compared.
- As in Terraform, nothing remembers a trigger: if the apply fails between both
  changes, the next plan no longer replaces the object.

### Conditions

A `precondition` is checked before a resource is handled, and a `postcondition` after it:

```hcl
resource "file" "site" {
  host    = host.web1
  path    = "/etc/nginx/sites-enabled/app"
  content = templatefile("site.conf", { port = var.port })
  lifecycle {
    precondition {
      condition     = var.port > 1024
      error_message = "The application does not run as root: its port is over 1024."
    }
    postcondition {
      condition     = strcontains(self.content, "listen")
      error_message = "The site listens to nothing."
    }
  }
}
```

- `condition` can use all that the resource can, with `each` and `count`.
  `error_message` is optional, and cannot show a sensitive value.
- `self` is the resource, in a `postcondition` only. For a resource of a machine, it holds the declared
  arguments: nothing else is read. For one of a provider, it is the whole object.
- What a condition uses is a dependency.
- A condition is checked by `validate`, `test` and `plan` as soon as its values are known. The
  plan names those that depend on what does not exist yet: the apply checks them.
  A false `precondition` stops it before the change; a false `postcondition` leaves the change,
  and stops what depends on it.
- `destroy`, `run` and `import` check no condition.
- A [data source](#data-sources) can have both. It is not read before its `precondition` is true.
- An `output` can have `precondition` blocks, without `lifecycle`. The value is not saved when one is false.

`lifecycle` has no other setting. What `action_trigger` does in Terraform is in the
[`action` blocks](#actions): `triggered_by` for what follows a creation or a change, and `on_delete` for
what follows a removal. An action has no condition of its own.

## Existing machines

`tofa discover` reads what a package has on a declared host, and writes the
resources that declare it. It changes neither the host nor the state:

```console
$ tofa discover web -package=nginx -privileged > nginx.hcl
Hidden, give its value: /etc/nginx/tls/site.key: others cannot read it on the machine
Read the result before you keep it: a secret may be left in it.
$ export TOFA_VAR_nginx_tls_site_key_content="$(ssh web sudo cat /etc/nginx/tls/site.key)"
$ tofa plan
```

The plan then only has resources to adopt. For each `-package`, the result
declares:

- the package;
- its services that run or start with the machine, unless only other services
  start them;
- its configuration files whose content changed since the installation;
- the files, the directories and the links added in its configuration
  directories, and the changes made to its services in `/etc/systemd/system`.

The packages that it needs and that are made from the same source, such as
`nginx-common`, are read with it, except on Arch Linux.

| Option | Meaning |
| --- | --- |
| `-package=NAME` | package to look for; can be repeated |
| `-privileged` | read as root, and declare `privileged = true` |
| `-out=NEWDIR` | write a [module](#modules) in a new directory, with the contents of the files next to it, and show how to call it |

**Read the result before you commit it.** A file that others cannot read on the
machine, or that looks like it holds a password, a token or a private key, is
hidden: its content is a [sensitive variable](#secrets), and a comment tells what
its value is. This is a guess: a secret that looks like nothing known is written in
clear.

- What is already in the configuration or in the state is left out.
- A file that is binary, larger than 256 KiB, special, or that cannot be read is
  not declared: a comment tells why.
- Once a file is managed, removing its declaration deletes it from the machine:
  `tofa state rm` it first to keep it.
- The names of the resources come from the paths. A name that is already used gets
  the one of the host.

## Modules

A module is a directory of configuration that others call, with their own
values. This one, in `modules/motd/`, writes a welcome message:

```hcl
variable "host" { type = host }

variable "text" {
  type    = string
  default = "Welcome"
}

resource "file" "motd" {
  host    = var.host
  path    = "/etc/motd"
  content = "${var.text}\n"
}

output "path" { value = file.motd.path }
```

A `module` block calls it:

```hcl
module "motd" {
  for_each = host.web
  source   = "./modules/motd"
  host     = host.web[each.key]
  text     = "This is ${each.key}"
}

output "messages" {
  value = [for motd in module.motd : motd.path]
}
```

- `source` is the path of the directory from the one of the file. It starts
  with `./` or `../`, and cannot use a variable. It can also be the address of a
  [remote module](#remote-modules).
- The other arguments are the variables of the module. Those without a default
  are required, and `null` stands for the default.
- A module declares no `host`: it gets its machines through variables whose type
  is `host`. The caller gives a reference, such as `host.web1`, and the module
  uses `var.host` as the host of its resources, or reads `var.host.address`.
- A module only sees its own declarations, and its caller only sees its
  outputs, such as `module.motd["web1"].path`. What uses an output, or has the
  module in its `depends_on` or `triggered_by`, comes after all the resources of
  the module.
- A module can call other ones, but not itself.
- Its resources and actions have its name in their address, such as
  `module.motd["web1"].file.motd`. A resource that moves into a module, or out of
  one, keeps what it manages: only the state changes.

### Remote modules

A module can also come from a Git repository, at a version whose signature is
checked:

```hcl
trust "github.com/org" {
  keys = ["./keys/org.asc"]
}

module "nginx" {
  source  = "github.com/org/modules//nginx"
  version = "~> 1.2"
  host    = host.web1
}
```

`tofa init` installs it, and is the only command that downloads anything:

```console
$ tofa init
github.com/org/modules v1.2.3: downloading
github.com/org/modules v1.2.3: installed, the tag v1.2.3 signed by SHA256:zfkYrqU74lKao2AP46p+SwAbnketLFlUiz/iNCjc2iE
The versions are in .tofa.lock.hcl: commit this file.
```

#### Address and version

| `source` | Repository |
| --- | --- |
| `github.com/ORG/REPO` | one of GitHub, over https |
| `https://git.example.org/TEAM/REPO.git` | another one, over https |
| `ssh://git@git.example.org/TEAM/REPO.git` | another one, over ssh |

- `//DIR` after the repository is the directory of the module in it.
- `version` chooses among the tags such as `v1.2.3` or `1.2.3`, with the same
  constraints as [for a provider](#providers). Each call has its own version:
  two modules can use two versions of a repository.
- Without `version`, `?ref=` at the end names another tag, or a commit by its
  whole name: `github.com/org/modules//nginx?ref=nginx/v1.2.3`. A branch is
  refused, because its files change.
- Neither uses a variable. No address holds a password.

`tofa` runs the `git` of this computer, which reaches a private repository as it
does for you: with its configuration, your ssh keys and your credential helpers.
It asks no question: when an access is missing, `init` stops and shows the
command to try. `tofa` keeps no credential.

`tofa get` installs the remote modules alone, and leaves the providers as they are in the
lock file. `tofa get -update` is `tofa init -upgrade` for the modules.

A remote module only sees its repository. Its files, its templates and the
modules that it calls with `./` or `../` are read there, not next to its caller; it
can call other remote modules. It names no provider by a path, and reads no
state of another configuration. In a repository, a symbolic link becomes a
copy of what it leads to; a repository with a link that leads outside or to nothing is
refused. Submodules are left out, and the files of Git LFS are not downloaded.

#### Trusted keys

A `trust` block tells which keys sign the modules of a repository,
`github.com/org/modules`, or of all those of an organisation, `github.com/org`. The
most precise name counts alone. `keys` lists files to commit next to the
configuration, each with one OpenPGP public key, as `gpg --armor --export` writes
it, or with SSH public keys, one per line.

Only the configuration that is applied has such blocks, or the
[stack](#stacks) for all its units: a module that has one is refused. A remote
module that calls others does not choose their keys either. The keys of your
keyring, those of the configuration of git and what GitHub shows as "Verified"
do not count.

The signature is the one of the tag, or the one of the commit when the tag has none.
Without a key for a repository, `init` shows which key signed, and what to
write. Ask the owner whether this is their key: the message only repeats what the
repository tells.

When no key is declared, or nothing is signed, a module is refused unless you
name its repository: `tofa init -allow-unsigned=github.com/org/modules`. The
lock file remembers it, with `unsigned = true`, for this version only. A signature
from another key than those declared is always refused.

What a signature proves:

- the one of a tag proves that the owner of the key gave this name to these files;
- the one of a commit only proves who made the commit. Whoever can write in the
  repository can put the tag of a version on an older commit;
- none of them tells that the module does no harm: read it, as it changes your
  machines.

An OpenPGP key that was revoked is refused, once the file that you keep tells it. One
that has expired is accepted for what it signed before. To stop trusting an SSH key,
remove it from its file.

#### Locked versions

`.tofa.lock.hcl`, the file of the [providers](#installation-of-the-providers), also
holds the commit of each version, the key that signed it and the hash of its files.
Commit it. `init` keeps these versions; `tofa init -upgrade` chooses the newest ones
that fit, and warns when the key is another one. When `init`
asks the repository, a tag that names another commit than the locked one is an
error, even with `-upgrade`.

The files are in a cache shared by all the configurations, `tofa/modules` in the
cache directory of the user, or `modules` in the directory `TOFA_CACHE_DIR`. Every
command that evaluates the configuration checks them first: their hash is the
one of the lock file, and their signature is from a key that is still trusted.
None of this needs the network. These errors tell what to do:

| Error | Meaning |
| --- | --- |
| `it is not installed: run tofa init` | the lock file does not have what the configuration asks for |
| `it is not installed on this computer` | the lock file has it, the cache does not |
| `they were changed` | the files of the cache are not those of the lock file: `init` gets them again |
| `the tag was moved` | the repository has other files under the same version: ask its owner why |
| `It is not one of the keys that are trusted` | the module is signed with a key that you did not declare |

### Start from a module

`tofa init -from-module=SOURCE` copies the files of a module, with its subdirectories, in a
directory that has no `.hcl` file yet, then installs what they need. SOURCE is a directory or a
remote module, whose version is in the address:

```bash
mkdir web && cd web
tofa init -from-module=../modules/web
tofa init -from-module='github.com/org/modules//web?ref=v1.2.0' -allow-unsigned=github.com/org/modules
```

- The copy is no longer tied to the module. No file is ever replaced.
- No configuration has a `trust` block yet: a remote module needs `-allow-unsigned`.

### Install without changing the versions

- `tofa init -lockfile=readonly` fails when `.tofa.lock.hcl` would change, which a CI can use to
  refuse a lock file that was not committed.
- `tofa init -get=false` installs the providers only: the remote modules must be there already.

## Providers

A provider manages what is on no machine: the servers of a cloud, a DNS record,
a random password. `tofa` runs the existing providers of Terraform and OpenTofu
that speak the version 5 or 6 of their protocol:

```hcl
providers {
  random = { source = "hashicorp/random", version = "~> 3.7" }
}

resource "random_password" "db" {
  length = 24
}

resource "file" "password" {
  host    = host.web1
  path    = "/etc/app/password"
  content = random_password.db.result
}
```

- `source` is the address of a published provider, installed by
  [`tofa init`](#installation-of-the-providers) from a registry or from the
  [releases of a repository of GitHub](#providers-of-github), or the path of a program, from the
  directory of the file, which starts with `./` or `../`. Only run a provider
  that you trust: it is a program that runs on this computer, as you.
- `version` tells which versions of a published provider fit: `3.7.2`, or
  constraints such as `~> 3.7` (3.7 or later, before 4) and `>= 3.5, != 3.6.0`.
  Without it, all of them do. A version such as `4.0.0-beta1` is only chosen
  when a constraint names one.
- A type of resource belongs to the provider whose name it starts with. It has
  no `host`, and the arguments that the provider documents. `for_each`, `count`,
  `depends_on`, `lifecycle` and `dynamic` blocks work as elsewhere.
- Where the documentation of a provider has a "nested attribute", its value is
  written after an `=`: `rule = [{ port = 80 }]`. A block has none: `rule { port = 80 }`.
- `provider "NAME" { ... }` configures a provider that needs it. Only the
  configuration that is applied has this block; a module lists the providers it
  uses.
- The provider runs on this computer, unless its block tells that it runs
  [on a machine](#providers-on-a-machine).

What a provider only knows once it has made an object is shown as
`(known after apply)`, also in the files and the outputs that use it. During the
apply, each of them gets its value just before it is changed. `apply` stops
when a change is then no longer the one that the plan announced, and never
overwrites a file that the plan could not see. A `count` or a `for_each`
cannot depend on such a value.

An attribute that the provider says is sensitive is never shown, nor are the
files and the outputs that use it. The state has it, encrypted by default.

The objects are read again by each plan, which shows what changed outside of
`tofa`:

- A change that the provider cannot make in place deletes the object, then makes
  another one: the plan says `replace`, and for which attributes.
- An object whose creation failed halfway is kept in the state, and replaced by
  the next `apply`.
- An object whose address changes is deleted and made again.
- Keep the provider in the configuration until its objects are deleted.

An interruption, such as Ctrl-C, lets the changes under way end, so that no
object is lost, and starts no other one. A second one stops at once. A command that
tofa runs on its own computer also gets the Ctrl-C of the terminal, and may stop.

### Existing objects

`tofa import` starts to manage an object that was made outside of `tofa`, and does
not change it. Declare its resource first, then give its address and the ID of the
object:

```console
$ tofa import 'random_uuid.name["web1"]' 5a3c1f0e-8d1b-4c0e-9a55-0f6f3d1c2b7a
random_uuid.name["web1"]: imported, nothing else was changed
  id: 5a3c1f0e-8d1b-4c0e-9a55-0f6f3d1c2b7a
To see what the next apply will change, run tofa plan.
```

- The documentation of the provider tells what the ID of each type is, and which
  types can be imported.
- The next `plan` shows what differs between the object and its declaration. Read
  it before the `apply`: a difference may replace the object.
- An address that is already in the state is refused: `tofa state rm` it first.
- A provider whose configuration depends on what does not exist yet cannot
  import.
- When the provider gives other objects with this one, the command names their
  types and does not import them.
- An ID can be a secret, such as a password. `tofa` does not show the one that it is
  given, but the shell may keep it in its history.
- A provider that uses a [tunnel](#tunnels), or that runs
  [on a machine](#providers-on-a-machine), finds the object there. The command then
  takes `-ssh-config`, as `apply` does.
- What is on a machine needs no import: `apply` manages what is already there,
  and [`tofa discover`](#existing-machines) writes its declaration.

### Data sources

A data source reads what a provider finds, and manages nothing:

```hcl
data "local_file" "license" {
  filename = "/usr/share/licenses/app/LICENSE"
}

resource "file" "license" {
  host    = host.web1
  path    = "/etc/app/license"
  content = data.local_file.license.content
}
```

- It has the arguments that the provider documents, `for_each`, `count` and
  `depends_on`. A reference to it is `data.TYPE.NAME`, or `data.TYPE.NAME["key"]`.
- Each command that compares or changes something reads it again, and the state
  does not keep it. When it depends on what a provider makes, it is read during
  the apply, as soon as that is made: its value is `(known after apply)` until
  then.
- It is also read after the changes of the resources of a machine, and of the actions,
  that `depends_on` or its arguments name, such as the file that it reads or the service
  that answers it. When none of them changes, the plan reads it. Only those that are named
  count, not what they depend on in their turn; a module counts as all that it has.
- When such a data source configures a provider that already has objects, a change of
  what it comes after stops the plan: the provider is needed to read them. Put these
  objects in another unit of a [stack](#stacks).
- `validate` and `test` do not read it: its value is not known there.
- `destroy` and `run` go on, with a warning, when it can no longer be read.

### Tunnels

A provider runs on this computer by default, and some of the APIs that it manages can
only be reached from their machine, such as the one of a k3s cluster. A tunnel leads
to them through the SSH connection of a host:

```hcl
tunnel "k3s" {
  host    = host.server
  address = "127.0.0.1:6443"
}

provider "kubernetes" {
  config_path = "~/.config/app/k3s.yaml"
  host        = "https://${tunnel.k3s.address}"
}

provider "helm" {
  kubernetes = {
    config_path = "~/.config/app/k3s.yaml"
    host        = "https://${tunnel.k3s.address}"
  }
}
```

- `address` is a name or an IP address and a port, as the host sees them.
- `tunnel.NAME.host` is `127.0.0.1`, `tunnel.NAME.port` a free port that is another
  one at each run, and `tunnel.NAME.address` both, as `127.0.0.1:PORT`. Only a
  `provider` block can use them, directly: elsewhere they would be a change each
  time. For the same reason, they are neither in the state nor in what a saved plan
  compares.
- `ssh` reaches the host with the same options and the same checks as for the
  [resources of the host](#hosts), when a provider first connects to the tunnel. The
  connection serves all the providers that use the tunnel, and is closed at the end
  of the command, also after an error or an interruption.
- The port only listens on `127.0.0.1`, but any program of this computer can connect
  to it during the command. The API still asks for its credentials.
- When a provider fails, the error also tells what the tunnel met: a host that
  cannot be reached, an SSH server that refuses (`AllowTcpForwarding no`), or nothing
  that listens at the address. A connection that is lost is not opened again.
- For a host whose connection is `"local"`, there is no tunnel: the values are those
  of `address`.
- `validate` and `test` open none: the values are not known there.
- Only the configuration that is applied has tunnels, not the modules.

The certificate of the API must be valid for `127.0.0.1`, as the one of k3s is, or
the provider needs the name to expect, such as `tls_server_name`.

`tofa` does not fetch the credentials of the API. In this example, the kubeconfig
of k3s, `/etc/rancher/k3s/k3s.yaml` on the machine, was copied to this computer,
where only its user can read it: it gives all the rights on the cluster. The same
credentials can also be given to the providers by sensitive variables. As they only
exist once the cluster runs, install it with a former `apply`, or in another unit of
a [stack](#stacks).

### Providers on a machine

With `run_on`, a provider runs on a machine instead of this computer:

```hcl
provider "local" {
  run_on     = host.server
  privileged = true
}

resource "local_file" "note" {
  filename = "/srv/app/note"
  content  = "This file is on the server.\n"
}
```

Prefer a [tunnel](#tunnels) when the provider only needs to reach an address: nothing
is sent, and the credentials stay on this computer. Run the provider on the machine
when it reads files there, such as credentials that must not leave it, runs its
programs, or uses a socket that is not a network port.

- `run_on` is a reference to a host. `privileged = true` runs the provider as root,
  with a `sudo` that does not ask for a password, as for the
  [resources of the host](#hosts). A provider that has arguments with these names
  keeps them.
- `tofa` sends the program through the SSH connection of the host, once for each
  command, when the provider is first needed, and tells it. It is compressed: a
  program of 66 MB is 20 MB to send. A plan that has to read or plan an object
  sends it too.
- The program is in a temporary directory that only its user can read, and listens
  on no network port: `tofa` speaks to it through the SSH connection. It stops and
  the directory is deleted at the end of the command, also after an error, an
  interruption or a lost connection.
- The files, the programs and the addresses that the provider uses are those of the
  machine, and so are its environment variables: those of this computer are not
  given to it, and only the level of the [logs](#logs) is added. A relative path starts from the directory where SSH opens a session.
- The objects come after what the `provider` block refers to, and after their own
  `depends_on`, which can name resources of the machine.
- A provider is configured by the plan as soon as its arguments are known, even if
  what it needs is only installed by the same apply. When it does not accept that,
  install this with a former `apply`, or in another unit of a [stack](#stacks). When the
  address of the host or an argument is only known after the apply of something else,
  the provider starts during the apply, just after it.
- `validate` and `test` reach no machine. They run the provider on this computer, to
  know its types and to check what is declared; the other commands do so too. The
  provider must exist for both platforms.
- For a host whose connection is `"local"`, the provider runs here, and `privileged`
  uses `sudo` when you are not root. The latter needs Linux.
- A provider runs on one machine. To change `run_on` has the objects looked for on the
  new machine, and those of the former one stay there: remove them first.
- `tofa state rm` does not need the machine.
- The configuration of such a provider cannot use a tunnel, which starts on this
  computer.

When the machine has another platform than this computer, `init` installs the
provider for both. It reaches no machine, so name the platform, and commit the lock
file that it changes:

```console
$ tofa init -platform=linux_arm64
hashicorp/local 2.5.3: already installed
hashicorp/local 2.5.3 for linux_arm64: downloading
hashicorp/local 2.5.3 for linux_arm64: installed, signed by E3E6E43D84CB852EADB0051D0C0AF313E5FD9F80
The versions are in .tofa.lock.hcl: commit this file.
```

Without it, `plan` and `apply` stop and tell the command to run. The machines are
those that `tofa` can manage: Linux on `amd64` or `arm64`. What is sent has the hash of the lock
file. For a provider that is a file, such as `./terraform-provider-app`, put the program for
another platform next to it, as `./terraform-provider-app_linux_arm64`.

When the connection is lost, or when the provider stops, the change under way fails and the
state keeps what was made before. An object that was being created may then exist
without being in the state: the error tells it. Look for it on the machine, then import
it or remove it. A connection that is lost is not opened again by the same command.

The machine sees all that the provider gets: its configuration and the values of its
objects, even sensitive. Only run a provider on a machine that you trust with them. A
hostile machine can also answer in place of the provider, thus give wrong values to
the objects of this provider, to its data sources and to what uses them. `tofa` takes
the types from the provider of this computer, bounds the size of the answers, and
replaces the control characters of the messages.

### Installation of the providers

```console
$ tofa init
hashicorp/random 3.7.2: downloading
hashicorp/random 3.7.2: installed, signed by E3E6E43D84CB852EADB0051D0C0AF313E5FD9F80
The versions are in .tofa.lock.hcl: commit this file.
```

`tofa init` installs the published providers of a configuration and of the
modules it calls, whose constraints are put together. Of the other commands,
only `get`, `providers lock` and `providers mirror` download anything. An address such as `hashicorp/random` is one of
`registry.opentofu.org`; another registry comes first, as in
`registry.example.com/org/name`. A registry that wants a token gets the one that
`tofa login HOST` keeps. It is typed without being shown, or read from the standard
input:

```sh
tofa login registry.example.com < token.txt
tofa logout registry.example.com
```

The tokens are in clear in `~/.config/tofa/credentials.json`, or in the file that
`TOFA_CREDENTIALS_FILE` names: only its user can read it, and `init` refuses it otherwise.
A token is only sent over HTTPS to the host it was given for, never to where this one sends
`tofa` for a file. `login` does not open a browser and does not try the token, and
`logout` does not revoke it. The tokens of OpenTofu are not read.

Before a provider is installed, `init` checks that:

- the publisher signed the list of the sums, with a key that the registry gives
  and that is not revoked. A key that has expired since is accepted for what it
  signed before;
- the archive has the sum of this list, for the version and the platform asked for;
- it has nothing but files, all inside of its directory, and one program with the
  name of the provider.

The registry tells which keys are those of a publisher: it is trusted for that.
When it has no key for a provider, `init` refuses it. To accept what the registry
gives without any proof of who made it, name this provider:
`tofa init -allow-unsigned=org/name`. The lock file remembers it, with
`unsigned = true`, for this version only.

`.tofa.lock.hcl` holds the version of each provider, the key that signed it and the
hashes of its files. Commit it: the others get the same files, or an error. `init`
keeps these versions; `tofa init -upgrade` chooses the newest ones that fit, and
warns when the key is another one. On a system or a processor that the file does
not know yet, `init` checks the archive with the hashes that are there and adds the
one of its files. `tofa init -platform=linux_arm64` does the same for the providers that
run [on a machine](#providers-on-a-machine) of another platform. OpenTofu keeps its own file, `.terraform.lock.hcl`, which `tofa`
neither reads nor changes.

The providers are in a cache shared by all the configurations, `tofa/providers` in
the cache directory of the user (`~/.cache` on Linux), or in the directory
`TOFA_CACHE_DIR`. `tofa` compares the hash of the files with the lock file before it
starts a provider, and refuses those that have changed. What is locked and in the
cache needs no network, not even for `init`.

Only the providers that speak the version 5 or 6 of the protocol can be used. `init`
refuses the others, and names the newest version that fits, if there is one.

`tofa providers` shows which module needs which provider, and has three subcommands:

```bash
tofa providers lock -platform=darwin_arm64   # lock them for other computers too
tofa providers mirror /media/usb/tofa         # copy them, for a computer without a network
tofa providers schema                         # what they manage, as JSON
```

- `lock` downloads and checks the providers, adds the hashes of the given platforms to
  `.tofa.lock.hcl`, and keeps nothing else. With addresses, it does so for these ones.
- `mirror` puts them in a directory, where `TOFA_CACHE_DIR=/media/usb/tofa tofa init` finds
  them without any network. The remote modules are not in it.
- `schema` starts each provider on this computer, without any configuration. Its
  `provider_schemas` has the names of `tofu providers schema -json`.

### Providers of GitHub

A provider can come straight from the releases of a repository of GitHub, without any
registry. The keys of a `trust` block, the same as [for modules](#trusted-keys), tell
who may sign it:

```hcl
trust "github.com/org" {
  keys = ["./keys/org.asc"]
}

providers {
  demo = { source = "github.com/org/tofa-demo", version = "~> 1.0" }
}
```

```console
$ tofa init
github.com/org/tofa-demo//demo 1.0.0: downloading
github.com/org/tofa-demo//demo 1.0.0: installed, signed by E3E6E43D84CB852EADB0051D0C0AF313E5FD9F80
The versions are in .tofa.lock.hcl: commit this file.
```

- The name of the provider is `NAME` when the repository is called `tofa-provider-NAME`,
  `tofa-NAME-provider` or `terraform-provider-NAME`. For another repository, it is the name that
  the `providers` block gives it, `demo` here, or the one that follows `//` in the source.
- The tag of a release is its version, such as `v1.2.3` or `1.2.3`. The release has the files that
  GoReleaser makes for a registry: `terraform-provider-NAME_VERSION_OS_ARCH.zip` for each
  platform, `terraform-provider-NAME_VERSION_SHA256SUMS`, and the detached OpenPGP
  signature of the latter, `terraform-provider-NAME_VERSION_SHA256SUMS.sig`. These files, and
  the program in the archives, can also start with `tofa-provider-NAME` or
  `tofa-NAME-provider`. The other
  releases do not count: a repository can also have modules. The mark "pre-release" of
  GitHub does not count either, only a version such as `1.0.0-rc1`.
- `init` checks the signature of the sums, then the sum of the archive. It refuses a
  key that is not declared or that was revoked, an altered file, and a release whose files are no
  longer those of the lock file, even when its owner signed them again.
- Without a key, or without a signature, `init` shows which key signed and what to
  write. `tofa init -allow-unsigned=github.com/org/tofa-demo` accepts the version without
  any proof of who made it, and the lock file remembers it. An SSH key of a `trust` block
  signs modules, not releases.
- `init` asks again, without any network, whether the key of the lock file is still
  trusted. The other commands only compare the files with the lock file.
- `tofa` has no account on GitHub and sends no credential, not even a token given to
  `tofa login`: it does not reach a private repository. GitHub answers 60 requests an hour to an address without account. Only
  the choice of a version makes some, one for each hundred releases, among the 1000 newest: what
  is locked is downloaded without them.
- `tofa providers lock` and `tofa providers mirror` check the signatures in the same way.
- `init` of a [saved plan](#saved-plan) has no key: it only installs files that have the hashes of
  the plan.

## Tests of a configuration

`tofa test` checks what a configuration or a module gives for some
values. It computes the configuration and reaches no machine, unless you
[name one](#tests-on-a-disposable-machine), so it needs neither an access nor a state. The tests are the `.hcl` files of its `tests/`
directory, such as `modules/motd/tests/text.hcl`:

```hcl
host "web" {
  address = "192.0.2.10"
}

variables {
  host = host.web
}

run "default" {
  assert {
    condition = file.motd.content == "Welcome\n"
  }
}

run "text" {
  variables {
    text = "Hello"
  }
  assert {
    condition     = strcontains(file.motd.content, "Hello")
    error_message = "The text is not in the file."
  }
}

run "wrong_text" {
  variables {
    text = ["a", "b"]
  }
  expect_error = "string required"
}
```

- Each `run` is a test, on its own. Its `variables` replace those of the file,
  and the variables without a default need a value. The environment
  variables `TOFA_VAR_NAME` and the files of values are not read.
- The `host` blocks of the file are names and addresses to give to a module.
- `condition` refers to the declarations of the configuration as they do
  between themselves, and to its outputs with `output.NAME`. When it is false, the
  values it uses are shown, unless they are sensitive.
- `expect_error` is a part of the error that the configuration must have. Such
  a test has no `assert`.
- The command exits with 1 when a test fails, or when there is none.

`-var` and `-var-file` give values to the variables that the file of a test leaves without one. `-filter=FILE` only runs
the tests of this file, such as `tests/web.hcl`, and can be repeated. `-test-directory=DIR` takes those of another
directory. `-verbose` shows the values that each test evaluates, and the plans of those that are applied.
`tofa validate` checks the files of the tests with the configuration, unless `-no-tests` is given.

### Tests on a disposable machine

A `run` with `apply = true` can also be applied, on a machine that you can afford to
lose:

```hcl
run "installed" {
  apply = true
  assert {
    condition = output.path == "/etc/motd"
  }
}
```

```console
$ tofa -chdir=modules/motd test -machine web=root@10.0.0.5
text.hcl default: pass
text.hcl text: pass
text.hcl wrong_text: pass
text.hcl installed: applied on 10.0.0.5 (host.web)
  file.motd: create done
  file.motd: delete done
text.hcl installed: pass
Tests: 4 passed, 0 failed.
```

`-machine HOST=[USER@]ADDRESS[:PORT]` puts a machine, reached over SSH, in the place of
`host.HOST`. It is repeated for each host, and `-ssh-config` works as with `apply`.
Without it, such a `run` is a test like the others, whose assertions on a value that is
only known after the changes are not checked.

- Only the command line names a machine. The addresses of the files, and even
  `connection = "local"`, are not used, and a host without a `-machine` is an error. An
  instance is named with its key: `-machine 'web["a"]=10.0.0.5'`.
- Each `run` is first checked without the machine. Then come an apply, without asking, a
  second plan, which must have nothing to do, the assertions, and the removal of all
  that was made. A resource `check` in the configuration is part of the apply.
- The removal is done after a failure too, and after an interruption, once the change
  under way has ended. A second interruption stops at once and leaves the rest on the
  machine.
- The state is a temporary one, with its own key: the one of the configuration is neither
  read nor changed. What could not be removed is listed.
- What was on the machine and is changed by the test, such as a file that already exists, does
  not come back as it was.
- An object of a [provider](#providers) is refused, unless its provider has a `run_on`:
  it would be made elsewhere than on the machine.

## Documentation of a module

`tofa docs` writes, in Markdown, what the files of a module tell to those who
use it:

- the first comment of `main.hcl`, without the lines of its license;
- its variables: description, type, default, and the messages of their
  validations;
- its outputs;
- its actions, with the command that does them;
- the types of its resources and of its data sources, its providers and the modules that it calls,
  with their versions.

It only reads the files: it needs no value, starts no provider and reaches no
machine. The default of a sensitive variable is not shown. The descriptions are
shown as they are written; only text between backticks becomes code.

```bash
tofa -chdir=modules/motd docs           # show it
tofa -chdir=modules/motd docs -write   # put it in modules/motd/README.md
tofa -chdir=modules/motd docs -check   # exit with 1 when this file is out of date
```

`-write` only replaces what is between these two lines of `README.md`:

```markdown
<!-- BEGIN_TOFA_DOCS -->
<!-- END_TOFA_DOCS -->
```

When there is no `README.md`, it creates one that has them. It refuses to
change a file without these lines: add them where the documentation goes.

`tofa docs -json` gives [the same and more to another program](#json-of-a-configuration).

## JSON for other programs

The names and the structure are those of tofa, not of Terraform: a host, an action or
an adopted file have no equal there. A program made for `terraform show -json` does not
read them; `jq`, or any tool that reads JSON with your own rules, does.

These rules are the same for what this section describes:

- `format` is a whole number. It stays the same when a new version adds members, such
  as a field or a value of a list of choices: ignore those that you do not know. It
  grows when a member is gone or has another meaning: refuse a format that you do not
  know. Each output has its own.
- `tofa_version` is the version of `tofa` that wrote it.
- Only JSON is on the standard output. The warnings, the errors and the other messages
  are on the standard error, and the exit code is the same as without JSON.
- The members of an object are sorted by name when the names are yours, such as those
  of the variables. The same input gives the same text, except its dates.
- What is sensitive is never there: its place is marked. The [outputs](#json-of-the-outputs) are not hidden, and
  `-show-sensitive` shows the values of the state.
- `-json-into=FILE` writes the JSON in a file beside the text, instead of replacing it, with `plan`, `show`,
  `state show`, `output` and `validate`. Only its user can read the file.
- An address, such as `module.web["a"].file.motd`, identifies a thing. Compare it, but do
  not take it apart.
- A member that says "if any" below is absent otherwise.

### JSON of what a command does

The commands that change something, `state list` and `workspace list` have `-json`, as with `tofu`: they
then write one JSON object on each line of the standard output, errors included, and ask nothing.
`-json-into=FILE` writes these lines in a file, beside the usual text.

```bash
tofa apply -auto-approve -json | jq -r 'select(.type == "apply_complete") | .hook.resource.addr'
tofa apply -json-into=apply.jsonl
```

- Each line has `@level` (`info`, `warn` or `error`), `@message`, `@module` and `@timestamp`. With a
  [stack](#stacks), `unit` names the unit.
- Some have a `type`: `version`, which comes first with the version of this format in `ui`,
  `planned_change`, `change_summary`, `apply_complete`, `outputs`, `diagnostic`, `resource_address` and
  `workspace_list`. The names are those of `tofu`, whose lines have more: tell them apart with `@module`.
- `change_summary` counts as `tofu` does: a replacement is one of `add` and one of `remove`. `actions` has
  the actions of `tofa`.
- A sensitive output has no value.
- `apply` and `destroy` need `-auto-approve` with `-json`, or a saved plan.

`plan -json` is another thing than with `tofu`: one object, which the next section tells.

### JSON of a plan

`tofa plan -json` writes the plan instead of showing it, and `tofa show -json
FILE` writes a [saved plan](#saved-plan), which needs its key, but no machine. With
`-out` too, `plan` saves the same plan. That of a stack has
[one plan for each unit](#json-of-the-plan-of-a-stack).
When `plan` fails, nothing is on the standard output. When it is only not complete, as [a
machine cannot be reached](#machines-that-cannot-be-reached), the plan is there and the exit
code is 1.

```bash
# What would be deleted, deleted and made again, or erased?
tofa show -json web.plan | jq -r '.changes[]
  | select(.action == "delete" or .action == "replace" or .erases) | .address'
```

| Member | Content |
| --- | --- |
| `format`, `tofa_version` | `1` and the version |
| `made_at` | when the plan was made |
| `destroy` | `true` when the plan removes all that is managed, absent otherwise |
| `changes` | the changes, in the order of the plan |
| `unchanged` | the resources, the objects and the actions with nothing to do, as in `changes`, with the action `no change` |
| `outputs` | the outputs that change, by name |
| `unreachable` | the machines that cannot be reached, if any: `hosts`, their names, `address` and `reason`, what `ssh` told |
| `set_aside` | what stays as it is because of them, if any: `address`, `host` if any, `reason`, and `unreachable`, the address of the machine |
| `waves` | with [`-wave`](#waves), or [after waves that stopped](#after-waves-that-stopped): `hosts`, the names of the hosts of each wave, and `max_failures`, such as `2` or `20%`, and `health_checks`, the addresses of the [health checks](#health-checks) to do; `unfinished`, the hosts [that come first](#after-waves-that-stopped), and `lost`, those of them that cannot be reached |
| `gone_hosts` | [the hosts that leave](#hosts-that-leave), if any, by block: `block`, its address, `hosts`, their names, and `known`, how many hosts of the block the state has |
| `choice` | [the hosts that are chosen](#some-of-the-hosts), if not all: `hosts`, their names, `labels`, the values by name, and `targets`, [the addresses](#some-of-the-resources) |
| `left_out` | the addresses of what the choice leaves out, if any |
| `replace` | the addresses that [`-replace`](#replacing-an-object) gives, if any |
| `variables` | by name: `sensitive`; `value`, absent when it is sensitive or when the variable has none |
| `state` | `encrypted` or `clear` when the apply changes [the form of the state](#state-in-clear), absent otherwise |
| `configuration` | what the files declare, as in the [JSON of a configuration](#json-of-a-configuration) without its first two members, and with the modules that it calls: each one of `modules` has the same members in `module` |

A change has:

| Member | Content |
| --- | --- |
| `address` | its address; `former` is the one that it had before, if it is renamed |
| `kind` | `resource` for a resource of a machine, `object` for one of a provider, `action` |
| `type` | the type, such as `file`; `provider` is the name of the provider of an object |
| `host` | the name of the host, if any |
| `action` | `create`, `update`, `replace`, `delete`, `run`, or, when only the state changes, `adopt`, `refresh`, `rename` or `forget`; `no change` when the apply has to look first |
| `unanswered` | `true` when the machine cannot tell yet whether it is done: the apply looks again |
| `restarts` | `true` when the machine restarts to run the [system](#installation-of-a-system) that is installed |
| `after_system` | address of the `system` that the change waits for |
| `may_overwrite` | `true` when what this system brings is overwritten, which the plan cannot show |
| `drifted` | whether it changed outside of tofa since it was last applied |
| `spared` | `true` when the object is left as it is instead of being deleted, as `destroy = false` tells |
| `purged` | `true` when a package is deleted with its [configuration files](#purge) |
| `erases` | what a [disk](#disk-that-is-not-empty) holds and loses, such as `10G, ext4 "photos"` |
| `before` | what was found, `null` when there is nothing |
| `after` | what it becomes, `null` when it is removed |
| `applied` | what was last applied, only when it is not the same as `before`. The difference is the drift when `drifted` is true. What is [ignored](#arguments-that-change-by-themselves) is as it was found |
| `replaced_for` | with `replace`, the arguments that cannot change without another object, if any |
| `unfinished` | `true` when the creation of the object failed the last time: it is replaced |
| `replace_reason` | when no change needs the replacement: `tainted` if `tofa taint` asked for it, `requested` if `-replace` did |
| `triggered_by` | the changes that trigger an action or a replacement, if any |
| `depends_on` | the addresses that it comes after, if any |

`before`, `after` and `applied` have:

| Member | Content |
| --- | --- |
| `values` | the attributes that are known and not sensitive, by name. Those of a resource of a machine are texts. `after` has those that are declared, which can be fewer than those of `before` |
| `sha256` | the sum of the content of a file, never the content |
| `sensitive` | the names of the attributes that are, or were, sensitive: a whole attribute is hidden when a part of it is |
| `unknown` | the names of those that are known after the apply |
| `partial` | of those of `unknown`, the ones that are known in part, by name, with `null` for the rest |
| `unknown_parts` | the paths of these `null`, such as `rule[0].id`. Those of a set are in the order of `partial` |
| `brought` | the versions of the packages that came with a package, by name |

All but `values` are absent when they have nothing.

An output has `action` (`create`, `update` or `delete`), `before` and `after`, `sensitive`
and `unknown`. Both values are `null` when it is sensitive, and `after` is when it is
known after the apply.

The JSON is made with the plan. For a plan that an earlier `tofa` saved, it is the one
of that version, without `tofa_version` and what came with it. A saved plan that this
version cannot read is refused.

A plan has no member for its checks: a validation of a variable that is false stops
`plan`, and there is no plan.

### JSON of the plan of a stack

`tofa plan -json` on a stack, and `tofa show -json` on its saved plan, give:

| Member | Content |
| --- | --- |
| `format`, `tofa_version`, `made_at` | as in the [JSON of a plan](#json-of-a-plan) |
| `destroy` | `true` for a plan that removes all that the units manage, if any |
| `units` | the units in their order: `name`, `depends_on` if any, `plan`, which is the JSON of its plan, and `reason` when `plan` is `null` |

```bash
# Which units are left for another plan?
tofa show -json prod.plan | jq -r '.units[] | select(.plan == null) | .name + ": " + .reason'
```

### JSON of a configuration

`tofa docs -json` writes what the files of a directory declare, before anything
has a value. Like `tofa docs`, it needs no value, no provider and no machine, and does
not read the modules that the directory calls.

```bash
# Which resources use the variable domain?
tofa docs -json | jq -r '.resources | to_entries[]
  | select(any(.value.arguments[].references[]; . == "var.domain")) | .key'
```

| Member | Content |
| --- | --- |
| `format`, `tofa_version` | `1` and the version |
| `description` | the first comment of `main.hcl`, if any |
| `variables` | by name: `type`, in HCL; `required`; `default`, if any; `sensitive`; `description` and `validations`, if any, a list of `message`, or `condition` in HCL without a message |
| `locals` | by name: `references` |
| `outputs` | by name: `sensitive`; `references`; `description`, if any |
| `hosts`, `tunnels` | by name: `arguments` |
| `remote_states` | the list of their names |
| `providers` | by name: `source`; `version`, the constraint, if any; `arguments`, those of the `provider` block |
| `resources`, `data`, `actions` | by address, without any key of instance: `type`; `provider`, its name, if it is not a type of tofa; `arguments` |
| `modules` | by name: `source`; `version`, if any; `arguments` |

A part that has nothing is absent. `arguments` holds every argument of the block by name,
`host`, `count`, `for_each`, `depends_on` and `triggered_by` included, and the nested
blocks. Each one has `references`, the sorted list of the declarations that it names, such
as `var.domain`, `file.motd` or `module.web`: `[]` for a constant. The value itself is not
there, because a literal may be a secret. The default of a sensitive variable is not
there either. The `lifecycle`, `state` and `trust` blocks are left out.

### JSON of a validation

`tofa validate -json` writes whether a configuration is valid, or all the units of
a stack until one is not. It exits with 1 when it is not, as without `-json`.

| Member | Content |
| --- | --- |
| `format`, `tofa_version` | `1` and the version |
| `valid` | whether there is no error |
| `error_count`, `warning_count` | how many there are |
| `diagnostics` | the errors and the warnings, in the order of the files |

A diagnostic has `severity`, `error` or `warning`; `summary` and `detail`; `range`, if any,
with `filename`, `start` and `end`, each with `line`, `column` and `byte`, which start at 1,
1 and 0; and `unit`, the name of the unit of a stack. All but `tofa_version`, `format` and
`unit` are named as in `terraform validate -json`: what reads its diagnostics can
read these, if it does not ask for `format_version`.

### JSON of the state

`tofa show -json` writes the state. It has no `tofa_version`: it is the one of the state,
which keeps its `format` whatever version reads it.

| Member | Content |
| --- | --- |
| `format` | `1` |
| `serial` | a number that grows each time the state is written |
| `resources` | the resources of the machines, by address |
| `objects` | the objects of the providers, by address, if any |
| `pending` | the actions that are still to do, by address, if any |
| `actions` | the actions to do once a resource is removed, by address, if any: the members of a resource, and `triggers` |
| `outputs` | the outputs of the last apply, by name, if any: `value`, `type` and `sensitive` |

A resource has `type`; `host`, the name of its host, then `connection`, `address`, `user`
and `port`, to reach it; `privileged`; `sensitive`, when its content is; `adopted`, when it
was there before; `tainted`, when the next `apply` replaces it; `attributes`; `options`, which tell how to delete it; `matches`, what is
ignored in its texts; `brought`, the packages that came with it; `depends_on`; and
`versions`, the `sha256` and the date, `applied_at`, of its last contents, the last one
first.

An object has `provider`, the name of its provider; `type`; `schema_version`; `value`, its
attributes; `sensitive`, the names of those that are hidden; `unfinished`, when its
creation failed; `tainted`, when the next `apply` replaces it; and `depends_on`.

In both, what is `false` or empty is absent. The text `"sensitive"` replaces the sum of a
sensitive content, an attribute whose name is in `sensitive`, and the value of a sensitive
output. The contents, what the providers keep for themselves and what undoes the changes are left out.

### JSON of the history

`tofa history -json` writes the [history of the changes](#history-of-the-changes). Its
exit code is 1 when an entry cannot be read, and the others are still there.

| Member | Content |
| --- | --- |
| `format`, `tofa_version` | `1` and the version |
| `entries` | the commands, the last one first |

An entry has:

| Member | Content |
| --- | --- |
| `number` | its place in the history, which grows by one |
| `command` | the name of the command, such as `apply` or `state mv` |
| `tofa_version` | the version that ran it |
| `started_at`, `ended_at` | when it started and ended; `ended_at` is absent as long as it runs, or when it was killed |
| `result` | `done` or `failed`, absent as `ended_at` is |
| `account` | the user and the computer |
| `actor` | the name that `TOFA_ACTOR` gave, if any |
| `commit` | the commit of the configuration, if it is known |
| `planned_at` | when the saved plan was made, if there was one |
| `replace`, `targets`, `excludes` | the addresses that `-replace`, `-target` and `-exclude` gave, if any |
| `serial_before`, `serial` | the `serial` of the state before the command and after it |
| `changes` | what it changed: `address`; `former`, if it had another address; `host`, if any; `action`, as in the [JSON of a plan](#json-of-a-plan), or `import`, `taint` or `untaint`; `erases`, `purged` and `restarts`, `true` when a disk that was not empty is erased, a package is deleted with its configuration files, or the machine restarts on the system that was installed; `result`, `done`, `failed` or `not made`, absent when it is not known |

### JSON of the outputs

`tofa output -json` writes the outputs of the last apply, by name: `value`, `type` and
`sensitive`. **It shows the sensitive values**, unlike all the others, and has no header:
it is the form of `terraform output -json`, which existing programs can read.

## Example modules

These modules can be used as they are or copied. They refuse a wrong value before
a machine is reached, and have tests. The page of each one gives its variables, its
outputs, an example and what to know before using it.

| Module | What it does |
| --- | --- |
| [debian](examples/modules/debian/README.md) | installs Debian on a machine that is started on the live system |
| [nginx](examples/modules/nginx/README.md) | serves a page with nginx |
| [ssh](examples/modules/ssh/README.md) | changes the settings of the SSH server, and puts the former ones back when they cut the access |
| [sysctl](examples/modules/sysctl/README.md) | sets parameters of the kernel |
| [firewall](examples/modules/firewall/README.md) | closes every port but the given ones |
| [dns](examples/modules/dns/README.md) | answers the DNS questions of one interface, such as the one of a VPN |
| [openvpn](examples/modules/openvpn/README.md) | runs an OpenVPN server that gives access to its machine |
| [k3s](examples/modules/k3s/README.md) | runs a Kubernetes cluster of one or several servers, without a network |
| [cilium](examples/modules/cilium/README.md) | gives this cluster its network |
| [inventory](examples/modules/inventory/README.md) | turns the machines of an inventory, such as NetBox or a file, into hosts with labels |
| [flux](examples/modules/flux/README.md) | makes a cluster follow a Git repository |

## Actions

An action is an operation, not a state: it is done once the resources of its
`triggered_by` have changed, and only once whatever their number.

```hcl
action "service_reload" "nginx" {
  host         = host.web1
  name         = "nginx"
  privileged   = true
  triggered_by = [package.nginx]
}
```

| Type | Arguments | What it does |
| --- | --- | --- |
| `service_reload` | `name` | reloads a unit of systemd |
| `service_restart` | `name` | restarts a unit of systemd |
| `command` | `command` | runs a command with `sh` |
| `health_check` | `command`, `tries`, `delay`, `timeout` | waits until the machine is well: see [Health checks](#health-checks) |

The plan shows the actions to do. They come after all the changes of their
machine, except those that something waits for with `depends_on`, which come
before it. A `check` then tells whether the service still works:

```hcl
resource "check" "nginx" {
  host       = host.web1
  command    = "curl -fs http://localhost/ > /dev/null"
  depends_on = [action.service_reload.nginx]
}
```

When the action is done, `apply` waits for the check, even if the plan had nothing
to show for it, and stops there if it fails. An action that fails, or that a failure prevents, stays to do for the
next `apply`. `tofa run action.TYPE.NAME` does one on demand, once
confirmed.

The removal of a resource triggers no action, unless `on_delete = true` asks for it:

```hcl
action "command" "sshd" {
  host         = host.web1
  privileged   = true
  command      = "systemctl try-reload-or-restart sshd"
  triggered_by = [file.sshd]
  on_delete    = true
}
```

Once `file.sshd` is deleted from the machine, sshd reads its files again. The state keeps
the action for that: it is done even if it is no longer declared, as with
`tofa destroy`, just after the removal and before the one of what the file
depends on. Its command must then succeed without the file.

### Health checks

A health check tells whether a machine is still well once it is changed. With
[`-wave`](#waves), the next wave waits for it:

```hcl
action "health_check" "web" {
  for_each = { web1 = "10.0.0.11", web2 = "10.0.0.12" }
  host     = host.web[each.key]
  command  = "curl -fsS --max-time 5 http://${each.value}/healthz > /dev/null"
  tries    = 10
  delay    = 3
  timeout  = 60
}
```

| Argument | Meaning |
| --- | --- |
| `command` | command to run on the machine with `sh`, which succeeds when the machine is well |
| `tries` | the largest number of tries; as many as `timeout` allows without it |
| `delay` | seconds between two tries, 1 by default |
| `timeout` | seconds for all the tries, 60 by default; a command that lasts longer is stopped |

- It has no `triggered_by`: any change of its machine asks for it, a removal or another action
  included. What only changes the state does not.
- It comes last: after all the changes of its machine, and of the other machines of its wave.
  Without `-wave`, it comes after all the changes. Nothing can have it in its
  `depends_on`: use a [`check`](#conditions) to wait for something in the middle of the changes.
- A machine that is not well [failed](#waves). Its changes are kept, and the check
  stays to do, as any other action: the next `apply` does it again.
- `tofa run action.health_check.NAME` does it on demand. The command must change nothing.
- An interruption does not wait for the next tries: the check stays to do.
- It is one of the operations that `-parallelism` counts, for all its tries.

## Rollback

A change of the firewall or of SSH can cut the access to a machine. With
`rollback`, the machine undoes it by itself:

```hcl
resource "file" "sshd" {
  host       = host.web
  privileged = true
  path       = "/etc/ssh/sshd_config.d/10-port.conf"
  content    = "Port 2222\n"
  validate   = "sshd -t -f %s"
}

action "command" "sshd" {
  host         = host.web
  privileged   = true
  triggered_by = [file.sshd]
  command      = "systemctl restart sshd"
  rollback     = 30
}
```

Before the change, tofa leaves a process on the machine. After it, it
opens a new SSH connection to confirm the change. When none succeeds in
`rollback` seconds, from 10 to 600, or when the change fails, the process puts
the former state back.

- On a resource, it covers the change of this resource: use it for what takes
  effect at once, such as `nftables`. The types are `authorized_key`, `cron`,
  `file`, `hostname`, `nftables`, `service`, `symlink` and `sysctl`.
- On an action, it covers the changes that triggered it since it was last done,
  even when an `apply` stopped before it. They are undone, then the action is
  done again. When there is none to undo, such as with `tofa run` on a
  machine that did not change, the plan says so.

It needs `privileged = true` and a machine reached over SSH. When the machine
restarts in the meantime, a unit of systemd undoes the change once the machine is
back, a few seconds after its services: until the end of the delay, it is in
`/etc/systemd/system`, and its files are in `/var/lib/tofa/guards`. Without systemd,
a restart keeps the change.

The removal of a resource that is no longer declared is not undone.

## Outputs

An output is a value that the configuration gives once it is applied:

```hcl
output "url" {
  description = "Address of the site."
  value       = "http://${host.web1.address}/"
}

output "database" {
  value     = "postgres://app:${var.password}@${host.web1.address}/app"
  sensitive = true
}
```

`apply` saves the outputs in the state when all went well, then shows them.
`tofa output` shows them again.

An output that uses a sensitive value needs `sensitive = true`: `plan`,
`apply`, `output` and `show` then hide its value. These commands show it:

```bash
tofa output database          # only the value, as in the configuration
tofa output -raw database    # the same without quotes nor a line end
tofa output -json database   # its value as JSON
tofa output -json            # all the outputs, for another program
```

- `-raw` writes a text, a number or a boolean, as it is: `tofa output -raw key >key.pem`. It refuses
  a list, an object and `null`, as `tofu` does.
- `tofa -chdir=live/web output url` shows the output of another configuration.

### Outputs of another configuration

A `remote_state` block reads the outputs that the last `apply` of another
configuration saved:

```hcl
remote_state "network" {
  source = "../network"
}

host "web1" {
  address = remote_state.network.web_address
}
```

`source` is the directory of the other configuration, which tells where its
state is and whether it is [encrypted](#state-in-clear). Without this directory, a
[`state` block](#state-in-a-bucket) tells it:

```hcl
remote_state "network" {
  state "s3" {
    bucket = "my-states"
    path   = "network/prod"
    region = "eu-west-3"
  }
}
```

The other state is only read, without its lock, and needs the same key when it is
encrypted. A `state` block has `encrypted = false` when the other state is in clear. An
output that is sensitive there is sensitive here. `validate` and `test` do not
read it: its outputs are unknown to them, as a variable without a value, so a
test cannot check what depends on them.

In a [stack](#stacks), `unit` names another unit instead, and the stack tells where its
state is:

```hcl
remote_state "network" {
  unit = "network"
}
```

The unit that has this block depends on the other one, as if its `inputs` used
`unit.network`: it is applied after it and destroyed before it. As long as the other one
was never applied, `plan` does not plan this one, and tells it. `validate` checks
that the other unit has the outputs that are used, without their values. Only the
configuration of a unit has such a block, not its modules, and it is only planned and
applied through a stack.

## Stacks

A stack applies several configurations, its units, in the order of their
dependencies. Each unit has its own state. A directory whose files have `unit`
blocks is a stack:

```hcl
# live/prod/stack.hcl
locals {
  env = "prod"
}

state "s3" {
  bucket = "my-states"
  path   = "prod"
  region = "eu-west-3"
}

unit "network" {
  source = "../../units/network"
  inputs = { env = local.env }
}

unit "web" {
  source = "../../units/web"
  inputs = {
    env     = local.env
    address = unit.network.address
  }
}
```

Another environment is another stack, `live/staging/stack.hcl`, with the same
sources and other values.

| Block | Arguments |
| --- | --- |
| `unit "NAME"` | `source`, the directory of a configuration, which starts with `./` or `../`; `inputs`, the values of its variables; `depends_on`, a list of units |
| `locals` | values for the inputs, which can use functions and other locals |
| `state "s3"` | as [in a configuration](#state-in-a-bucket): the state of a unit is at `PATH/NAME` |
| `state "local"` | whether the states on this computer are [encrypted](#state-in-clear) |
| `trust "REPOSITORY"` | as [in a configuration](#trusted-keys), for all the units |

`unit.NAME.OUTPUT` is an output of another unit, which is then applied before. The
configuration of a unit can also read them itself, with a
[`remote_state` block](#outputs-of-another-configuration) that names the unit.
What is sensitive stays so: the variable that gets it needs `sensitive = true`.

`validate`, `init`, `graph` and `output` work on every unit, one after the other, and
stop at the first failure.

`plan`, `apply`, `refresh` and `destroy` handle the units that do not depend on each
other at the same time, within the limit of `-parallelism`. `destroy` goes backwards.

- `apply` shows the plan of each unit and asks for each one, unless `-auto-approve` is
  given: the plan of a unit depends on what the former ones gave. The questions come
  one by one. For the same reason, `plan` does not plan a unit whose dependencies were
  never applied, and tells when they have changes to make.
- The lines of a unit stay together, under its name. When another unit has a question,
  the rest comes later, under the name again.
- A unit that fails, or whose changes are refused, keeps those that depend on it from
  starting. The others go on, and the command tells at the end what was not done.
- An interruption lets the changes under way end in every unit, and starts nothing else.
- A machine that several units manage is changed by one of them at a time. When a unit
  needs what another one does there, tell it with `depends_on`: no other order is kept.
- With `-wave`, the units come one after the other: the [waves](#waves) are those of one unit.

`-unit=NAME` works on one unit only, and the other commands need it:

```bash
tofa -chdir=live/prod apply
tofa -chdir=live/prod plan -unit=web -out=web.plan
tofa -chdir=live/prod show -json -unit=web
```

A stack takes neither `-var` nor `-var-file`, and the files of values of its units are not read; the variables of
the environment, `TOFA_VAR_NAME`, go to the units that do not get a value for them. Without a `state "s3"` block, the states
are in `.tofa/units`, next to the stack. `encrypted = false` is for all the units. The configuration of a unit has no `state`
block. Two stacks must not have the same bucket and path: they would share their
states.

A unit that is no longer declared keeps what it manages. The commands warn about
it on a computer that used it: put it back to destroy it.

## Hosts

A host is reached with the `ssh` command of the computer that runs
tofa, so its configuration, its `ssh-agent` and its jump hosts apply. `user`
and `port` replace those of the SSH configuration, and `-ssh-config` gives
another configuration file to `plan`, `apply` and `destroy`. Nothing is ever asked: the
key of the host must already be known, or [declared](#key-of-a-host), and a key with a
passphrase must be in the `ssh-agent`.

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
that is no longer declared are deleted too: the host must still be reachable. A plan names
[the hosts that leave](#hosts-that-leave).

### Host that something else starts

With `depends_on`, a machine is only reached once other resources, actions or modules are applied, such as those that
create it or turn it on:

```hcl
host "web1" {
  address       = "10.0.0.11"
  depends_on    = [action.command.start]
  start_timeout = 600
}
```

- As long as one of them has something to change, `plan` does not reach the machine: it shows what the host is to
  have as if nothing was there. The apply compares each resource before it changes it, and stops when it finds what
  the plan could not tell, such as a file that already exists. Without any change to wait for, the host is like the others.
- What the state already has on this machine is still read, at its last address. When it is off, it is
  [set aside](#machines-that-cannot-be-reached): this apply starts it, and the next one does the rest.
- `start_timeout` is the number of seconds that the machine may take to answer, 900 by default with `depends_on`, and 0
  without. Only the absence of an answer is waited for: another key, or a refused user, is an error at once.
  `Ctrl-C` ends the wait.
- With `for_each`, a host can wait for its own instance only: `depends_on = [action.command.start[each.key]]`.
- `-wave` refuses these hosts as long as they wait. So does a provider that goes through one of them, or runs there, when a
  [`system`](#installation-of-a-system) is to be installed on it.
- When the apply of something else only gives the `address` or the `host_key`, `depends_on` is not needed; `start_timeout` can
  still be.

### Key of a host

`host_key` is the fingerprint of the key that the SSH server of the machine must show.
A machine that was just installed can then be reached without a change of the
`known_hosts` file: read the fingerprint on the machine itself, such as on its console.

```hcl
host "web1" {
  address  = "10.0.0.11"
  host_key = "SHA256:QzNuVrA/7kLJ0Zq8sWm3YtXcVb5nDf1gHj2kPo9iUeE"
}
```

`ssh-keygen -l -f /etc/ssh/ssh_host_ed25519_key.pub` shows it, on the machine. Only
SHA256 is accepted. A list has several fingerprints, and any of them is enough: to
replace the key of a machine, add the new one first, then remove the former one.

- The connection is refused when the server shows another key, whatever the
  `known_hosts` files have. They are neither read for this host nor changed. The error
  tells which key was shown, and nothing was sent to the machine.
- It holds for all that goes through the host: its resources, its
  [tunnels](#tunnels), the [providers that run there](#providers-on-a-machine) and
  `tofa discover`. A connection that `ssh` already shares (`ControlMaster`) is not used,
  since it was not checked against this key.
- The key of a jump host is not checked with `host_key`: the configuration of SSH must
  know it.
- A server has a key of each type and shows one of them, ED25519 most of the time. Take
  the fingerprint of this one, or give all of them. `HostKeyAlgorithms`, in the
  configuration of SSH, chooses another type. The certificates of hosts are not used.
- The fingerprints cannot be sensitive. When one is only known after the apply of
  something else, the host is reached after it.
- To change `host_key` alone changes nothing on the machine: the plan is empty, and
  `apply` keeps the new value in the state, to reach the host once it is no longer
  declared. A [saved plan](#saved-plan) is refused when it would accept another key.
- The hosts of a configuration that have the same address need the same `host_key`. The
  units of a [stack](#stacks) have their own connections: each one checks its own
  `host_key`.
- `ssh` must be OpenSSH 8.5 or later on the computer that runs tofa. An older one is
  refused, for these hosts only.
- `tofa test -machine` does not use it: another machine takes the place of the host.
When it is gone for good, `tofa state rm host.NAME` removes its resources
from the state.

### Certificates and jump hosts

`tofa` runs the `ssh` of the computer: short-lived certificates and jump hosts are a matter of
its configuration, and need nothing in the files of `tofa`. This one, given with
`-ssh-config` or in `~/.ssh/config`, reaches the machines of a site through its jump host, with
the certificate of the user, and accepts the machines whose key an authority signed:

```text
Host *.paris.example.org !jump.paris.example.org
  ProxyJump jump.paris.example.org

Host *.example.org
  User deploy
  IdentityFile ~/.ssh/deploy
  CertificateFile ~/.ssh/deploy-cert.pub
  UserKnownHostsFile ~/.ssh/known_hosts_example
```

```text
# ~/.ssh/known_hosts_example
@cert-authority *.example.org ssh-ed25519 AAAA... authority of the machines
```

- **The certificate of the user** must be valid each time a connection starts. Each command opens
  its own, during its plan for most of the machines, and an `apply` goes on over them once the
  certificate has expired. A machine that is only reached later, such as one behind a
  [tunnel](#tunnels) or one that restarts, needs a certificate that is still valid then. A
  [saved plan](#saved-plan) has no certificate: `apply` opens new connections.
- A certificate in the `ssh-agent` works too, without `IdentityFile` nor `CertificateFile`:
  a tool that signs keys for some hours can add it there.
- The server refuses an expired certificate as any unknown key, with `Permission denied`, and
  this is an error that stops the plan: the machine is not
  [set aside](#machines-that-cannot-be-reached). `ssh-keygen -L -f ~/.ssh/deploy-cert.pub`
  shows until when a certificate is valid.
- **The certificate of a machine** has names, and `ssh` looks there for the one that it connects
  to: the `address` of the host, or the `HostName` of its configuration when it has one. When
  this is an IP address, `HostKeyAlias` gives the name of the certificate:

  ```text
  Host web1.paris.example.org
    HostName 10.36.10.11
    HostKeyAlias web1.paris.example.org
  ```

- **With [`host_key`](#key-of-a-host)**, the certificate of the machine is not looked at, neither
  its authority, its names nor its end: only the key of the machine counts, and a machine that has
  a certificate still shows it. The fingerprint of the authority is refused. Choose one for each
  host: `host_key` for a machine that has no certificate yet, such as one that was just installed,
  and the authority for the others. A configuration of SSH whose `HostKeyAlgorithms` only has
  certificates cannot be used with `host_key`.
- `host_key` does not check the jump host: its key, or the authority that signed it, must be in the
  `known_hosts` files.

`tofa` signs no key, and does not renew a certificate.

### Hosts that leave

With `for_each` or `count`, hosts can leave without any change of the files, and what they have
is then removed. The plan names them at its end:

```text
No longer declared, with their resources:
  2 of the 40 hosts of host.web: web["17"], web["23"]
```

`max_removed` limits how many hosts of a block may leave in one plan:

```hcl
host "web" {
  for_each = local.machines
  address  = each.value.address
  lifecycle {
    max_removed = "5%"
  }
}
```

- It is a number, such as `2`, or a share of the hosts of the block that the state has, such as `"5%"`.
  With more, `plan` and `apply` stop and nothing is changed. Without it, there is no limit.
- 5% of 10 hosts is none. `0` lets no host leave.
- It can use a variable, for the day when many must leave: `max_removed = var.max_removed`, with
  `-var max_removed=100%`. It is read even when no host is left, so it cannot use `each`.
- A machine that has another key and the same address and port does not leave: only the state
  changes. One that [cannot be reached](#machines-that-cannot-be-reached) does not count, as
  nothing of it is removed.
- It does not count the objects of a [provider that runs on](#providers-on-a-machine) the host, and
  does not protect a resource whose own `for_each` loses a key.
- **When the whole block is removed from the files, its limit is too.** `destroy` does not have it.
- `tofa state rm 'host.web["17"]'` takes a machine that is gone for good out of the state.

### Hosts of an inventory

The machines can come from what already lists them: a file, or the [data sources](#data-sources)
of any provider. The module [inventory](examples/modules/inventory/README.md) checks them and
makes their labels, and has an example for NetBox:

```hcl
module "inventory" {
  source   = "./modules/inventory"
  machines = csvdecode(file("machines.csv"))
}

host "machine" {
  for_each = module.inventory.hosts
  address  = each.value.address
  host_key = each.value.host_key
  labels   = each.value.labels
  lifecycle {
    max_removed = "5%"
  }
}

resource "file" "motd" {
  for_each = host.machine
  host     = host.machine[each.key]
  path     = "/etc/motd"
  content  = "${each.value.labels.name}\n"
}
```

`tofa apply -label rack=p01 -wave=5` then changes the machines of one rack, five at a time.

- **Key**: use the identifier that the inventory never changes, not the name of the machine. With it, a
  machine that is renamed, or gets another address, keeps what it has. When the key and the address
  change together, tofa takes it for another machine: it creates the new resources, then deletes the
  former ones, even if they are the same files.
- **Machines that are missing**: do not leave out a machine whose entry is not complete, such as one
  without an address: it would lose its resources. Refuse the plan instead, as the module does.
  An error names the instance that has it.
- **Answers in part**: many providers have a largest number of results, and do not tell when there are
  more. Set `max_removed`, and a `postcondition` on the data source that compares
  `length(self.NAME)` with this number.
- **Without an answer**, `plan` and `apply` stop and nothing is changed. A [saved plan](#saved-plan) asks
  the inventory again: it is refused without an answer, or when the answer changes what would be done.
- **Tokens**: give the one of the provider as a [`sensitive`](#secrets) variable, with `TOFA_VAR_NAME`. It is
  neither shown nor kept in the state. A saved plan has the values of the variables, and is encrypted.
- **Keys of SSH**: with a fingerprint for each machine in the inventory,
  [`host_key`](#key-of-a-host) needs no `known_hosts`. Whoever can write in the inventory then chooses
  which machine is trusted.
- `-label` does not remove what the hosts that left have, as they have no label any more.

## Plan and apply

`plan` compares the configuration, the state and the machine, and changes
nothing. `apply` shows the same plan and asks before making the changes.
With `-auto-approve`, `apply`, `destroy`, `run` and `state replace-provider` do not ask. With `-input=false`, a
question is an error, for a program that cannot answer.
It only answers the question: all that is refused otherwise still is.

- A resource that is no longer declared is deleted from the machine.
  `destroy` does it for all of them.
- A file that already exists as declared is adopted: only the state changes.
- A file changed outside of tofa is a drift. The plan shows the
  permissions, the SHA-256 sums and the content, as last applied and as found,
  then what it takes to go back to the declaration.
- `apply` changes up to ten machines at the same time, and each one step by
  step. A failure stops the rest of its machine and what depends on it; the
  other machines go on. What was done is kept.
- With `-wave=N`, `apply` changes N machines, with their actions, and goes on
  with the next ones only when all went well: see [Waves](#waves).
- With `-parallelism=N`, `plan`, `apply`, `destroy` and `run` do at most N
  operations at the same time: connections to the machines and requests to them
  during the plan, then changes, those of the objects of the
  [providers](#providers) included. With 1, all is done one by one; what does not
  depend on each other then comes in any order. In a wave of `-wave`, at most N
  machines change together. Without it, the plan reads all the machines at the same
  time, over connections opened ten at a time, and ten changes are made together.
  The plan always reads the objects of the providers one by one. The units of a
  [stack](#stacks) share these N operations, and at most N of them, or ten without this
  option, are handled at the same time.
- `apply` refuses to touch a resource that changed since the plan was shown,
  and checks each one after its change.

### Waves

A change that breaks the machines must not reach all of them:

```bash
tofa plan -wave=3 -max-failures=20% -out=web.plan
tofa apply web.plan
```

```text
Waves: web1, web2, web3 | web4, web5, web6 | web7.
  the next ones are not started when more than 20% of the machines of a wave fail
  health checks before the next ones: 7 (action.health_check.web)
```

- `plan`, `apply`, `destroy` and `run` take `-wave`. The machines are in the order of their
  first change in the plan, and a wave only starts once the former one is done.
- A machine **failed** when one of its resources or actions did, or was not made because of
  another one: it counts once, whatever the number of its resources. The other machines
  of its wave go on.
- Without `-max-failures`, one failure is enough: the next waves are not started.
  `-max-failures=2` allows two machines of each wave to fail, and `-max-failures=20%` a share
  of the machines of the wave: one out of five, and none out of four.
- The [health checks](#health-checks) of the machines come at the end of their wave, and a machine
  that is not well failed. Without any, a wave is done once its changes are.
- What was allowed is still a failure: the command tells each one and exits with 1, and the
  outputs are not saved. What depends on a machine that failed is not changed, in any wave.
- A machine that is lost during the changes failed. One that
  [cannot be reached](#machines-that-cannot-be-reached) when the plan is made is in no wave, and
  does not count.
- An object of a [provider](#providers) is on no machine: when one fails, no other wave starts,
  whatever `-max-failures` allows.
- What a machine needs must be in the same wave or in a former one: the plan is
  refused otherwise, and larger waves are needed.
- `-parallelism` still tells how many machines of the wave change at the same time.
  `-host` and `-label` choose the machines, and the waves are made of these ones.
- In a [stack](#stacks), the units come one after the other, and the waves are those of one
  unit. When too many machines of a wave failed, no other unit starts either.
- A [saved plan](#saved-plan) keeps its waves and its limit: `apply` then takes no other ones.

#### After waves that stopped

The next `apply` goes on where the last one stopped. What is done is not done again, and the
machines that were not finished come first:

```text
Waves: web2 | web4, web5, web6 | web7.
  the next ones are not started when a machine of a wave fails
  first, as the last apply did not finish them: web2
```

- A machine is **not finished** from the start of its wave until its changes and its health
  check succeed. The state keeps the names of these hosts, and nothing else for it: they are
  there even if the command is killed.
- They have waves of their own, with what they need on other machines. Nothing else is changed
  before they are well, **even without `-wave`**: one failure is then enough to stop.
- The [health check](#health-checks) of such a machine is done again, whether or not something
  is left to change on it. A new version of the configuration that repairs it is applied to it
  first.
- One that cannot be reached any more failed: a change that cuts a machine from the network
  does not go on to the next ones. Repair it, take it out with `tofa state rm host.NAME`, or
  allow it to fail with `-wave` and `-max-failures`.
- With `-host` or `-label`, the plan names those that are left out, and goes on without them.
- Ctrl-C lets the changes under way end, and stops the wait of a health check. The next waves
  are not started, whatever `-max-failures` allows.
- In a [stack](#stacks), each unit has its own. A saved plan starts with them too, and is refused
  if they are no longer the same.
- `destroy` and `run` do not start with them. A host that gets another name is no longer one of them.

### Some of the hosts

`labels` tells what a host is for, with the names and the texts that you want:

```hcl
host "web" {
  for_each = { web1 = "paris", web2 = "rome" }
  address  = "${each.key}.example.org"
  labels   = { role = "web", site = each.value }
}
```

`plan`, `apply`, `destroy` and `refresh` can then work on a part of them:

```bash
tofa apply -label role=web -label site=paris
tofa apply -host=web                  # all those of the block
tofa plan -host='web["web1"]' -host=db
```

- A host is chosen when it has one of the names of `-host`, and one of the values given for
  each label: `-label site=paris -label site=rome` takes both sites, and
  `-label role=web -label site=paris` the web servers of Paris only. A choice that fits no
  host is an error.
- The other hosts are not contacted, and nothing of them changes, in the state either. The plan
  tells in one line how much it leaves out, which is not an error. The host that runs tofa,
  with `connection = "local"`, is chosen as any other one.
- What the [providers](#providers) manage is left out too, except for a provider that
  [runs on](#providers-on-a-machine) a chosen host. The data sources of the others are read,
  unless they go through a host that is left out.
- What is chosen may need something that is left out. If the state has it as it is declared, its
  value is used. Otherwise the plan is refused, and names both: choose the other host too. It
  is the same for a removal that something left out still needs, and for a resource that
  comes from a host that is left out. For an object of a provider, a value that the provider
  writes in another way than the configuration counts as a change.
- An output that comes from something left out keeps its value until this is as declared.
- An action that is left out, and that a change triggers, is done by the next `apply` that
  includes its host.
- A [saved plan](#saved-plan) keeps its choice.
- In a [stack](#stacks), the choice is for the hosts of all the units, and a unit may have none.
- The configuration can read them, such as `host.db.labels.role`. To change them changes
  nothing on the machine. They cannot be sensitive.
- A host that is no longer declared has no label: `-host` still finds what it had.

### Some of the resources

`-target=ADDRESS` has `plan`, `apply`, `destroy` and `refresh` only look at a resource, one of its instances, an
action or all that a module has, with what they depend on. It can be repeated:

```bash
tofa plan -target=file.motd
tofa apply -target='file.site["web1"]' -target=module.monitoring
tofa apply -target=file.motd -label role=web    # both must fit
```

```text
Plan: 1 to create.
Left out by -target=file.motd: hosts: 3, resources and actions: 12.
The rest was not looked at, and may have changes to make: plan again without -target.
```

It is for a repair, or to make first what tells the number of instances of something else. Use a
plan of everything for the rest: the state may be ahead of a part of the configuration until then.

- The rest is neither read nor changed: neither its machines, nor its providers, nor its data sources.
  An output that comes from it keeps its value. The end of the apply tells it again.
- An address that fits nothing is an error, which it is not with `tofu`.
- `-exclude=ADDRESS` does the contrary: it leaves out what it names and what depends on it, and the command
  takes the rest. What is left out keeps what it needs. A command has either `-target` or `-exclude`.
- `-target-file=FILE` and `-exclude-file=FILE` do the same with each line of a file. Its empty lines and those that
  start with `#` do not count.
- **What goes with a change comes with it**: the actions that it triggers and the health checks of its
  machine. If one of them needs something that is left out and that is not as it is declared,
  the plan is refused and names it.
- `replace_triggered_by` of something left out marks it: the next plan that includes it replaces it.
  The former object of a `create_before_destroy` stays as long as something left out needs it.
- What is no longer declared is only removed when it is named, and not before what still needs it:
  the plan is then refused. An action with `on_delete` waits for the last removal that triggers it.
- `destroy` removes what is named and nothing that it depends on. It is refused when something else
  needs it, while `tofu` would remove that too.
- A [`system`](#installation-of-a-system) that does not run yet holds back its machine: nothing else is changed there
  before it, so choose the `system` too. It is never chosen alone for you.
- [`max_removed`](#hosts-that-leave) counts all the hosts of the block that are to leave, chosen or not.
  A machine that a [rollout](#after-waves-that-stopped) did not finish stays so until nothing of it is left out.
- A [saved plan](#saved-plan) keeps its targets. For a [stack](#stacks), it needs `-unit`. The
  [history](#history-of-the-changes) names them.

### Machines that cannot be reached

A machine that is off, or that the network does not lead to, does not keep the others from
being planned and changed. `plan`, `apply`, `destroy` and `refresh` set aside its resources
and all that needs them, and tell why:

```text
file.motd on web1: create
  ...

host.web2: unreachable
  ssh: connect to host 10.0.0.12 port 22: No route to host
  file.motd2 is set aside
  file.list on web1 is set aside: it needs file.motd2
  output.path is set aside: it needs file.motd2

Plan: 1 to create.
Not complete: 3 set aside because of a machine that cannot be reached.
```

- The command **exits with 1**, whatever was done: a script or a CI that expects a success
  stops. It is so with `-detailed-exitcode` too, and when nothing else is left to do.
  `apply` still asks before making the other changes, unless `-auto-approve` is given.
- What is set aside: the resources and the actions of the machine; what uses their values
  or comes after them, on any machine; the providers that [run on it](#providers-on-a-machine)
  or go through it, with their objects and their data sources; and the outputs that come from
  any of these. A `count` or a `for_each` that comes from it has unknown instances: all those of
  the block are.
- Nothing of it changes in the state, and an output keeps its value. What no longer is
  declared, or that `destroy` removes, stays as long as something set aside needs it. A
  resource that goes from one machine to another waits for both.
- When a change that is made triggers an action that is set aside, the state remembers that
  the action is still to be done. When it asks with `replace_triggered_by` to replace a
  resource, the resource is marked as with `tofa taint`. The next plan that reaches the
  machine does it.
- A machine that is lost during the plan is set aside as well. When it is lost during the
  changes, its change fails, and the error names each change that was not made because of it.
  With `-wave`, it is one of the machines of the wave that [failed](#waves).
- A [saved plan](#saved-plan) leaves what it set aside, even if the machine is back when it
  is applied: `apply` does not contact it. If another machine cannot be reached by then, nothing
  is changed.
- In a [stack](#stacks), a unit is left as it is when it reads an output that is set aside,
  when it only comes after a unit that is not complete, or when it needs a unit that is left.
  `destroy` keeps the units that one that is not complete needs. The others go on.
- The machines that do not answer are waited for together, up to 64 of them: after two
  seconds, a connection no longer counts for `-parallelism`, and the next one starts.

Only a machine without an answer is set aside: no route, a refused connection, or no answer
in time. All the rest is an error that stops the plan, as somebody has to look at it: a name
that has no address, a key of the server that is not the expected one, a user that is refused,
a `sudo` or an agent that fails. `run`, `import`, `discover` and `test` need their machines,
and fail without them.

### Changes in the exit code

With `-detailed-exitcode`, the exit code of `plan` tells a CI whether there is something
to do, as the one of `tofu plan` does:

| Code | Meaning |
| --- | --- |
| 0 | nothing to change |
| 1 | an error, **also when the command line is wrong**, or [a machine that cannot be reached](#machines-that-cannot-be-reached) |
| 2 | there are changes to make |

```bash
tofa plan -detailed-exitcode -out=web.plan && code=0 || code=$?
case $code in
  0) echo "nothing to do" ;;
  2) tofa show web.plan ;;
  *) exit 1 ;;
esac
```

- 2 is never an error: a mistake in the command line exits with 1 too.
- All that `apply` would do counts: a change of an output alone, an object to adopt, and a
  state that is only [written in another form](#state-in-clear). With `-refresh-only`, it is
  what would be recorded, and with `-destroy`, what would be removed.
- For a [stack](#stacks), it is 2 when a unit has changes, or cannot be planned before
  another one is applied, and 1 when a unit fails, whatever the others have.
- What is shown is the same, with `-json` and `-out` too.

### Looking for drifts

A timer can look for what was changed outside of `tofa`:

```bash
tofa plan -refresh-only -detailed-exitcode -json >drifts.json && code=0 || code=$?
case $code in
  0) echo "no drift" ;;
  2) jq -r '.changes[] | "drift: " + .address' drifts.json ;;
  *) # Without JSON, it is an error. With it, only some machines are missing.
     [ -s drifts.json ] || exit 1
     jq -r '(.unreachable[] | "unreachable: " + (.hosts | join(", "))), (.changes[] | "drift: " + .address)' drifts.json ;;
esac
```

`-refresh-only` compares the state with what is there, whatever the files declare: a change of the
configuration that is not applied yet is not a drift, and is not there. The three cases do not mix:

| Exit code | Standard output | Meaning |
| --- | --- | --- |
| 0 | JSON | every machine was read, and nothing changed |
| 2 | JSON | every machine was read, and `changes` has the drifts: `refresh` for what is not the same, `forget` for what is gone |
| 1 | JSON | [some machines cannot be reached](#machines-that-cannot-be-reached): they are in `unreachable`, what is on them in `set_aside`, and the drifts of the others in `changes` |
| 1 | nothing | an error, which is on the standard error |

- It writes nothing, neither the state nor [its history](#history-of-the-changes), and takes no
  lock: it neither waits for an `apply` nor stops one. While an `apply` runs, what it has just
  changed can look like a drift: look a second time before you wake somebody up.
- It needs the key of the state, the access to the machines, and the providers with their
  credentials.
- For a [stack](#stacks), the JSON has a [plan for each unit](#json-of-the-plan-of-a-stack), in
  `.units[].plan`.
- For the changes that are still to be applied, `tofa plan -detailed-exitcode -json` has them
  together with the drifts that `apply` would undo: `drifted` is `true` for those.
- `apply` puts back what is declared. To keep what was found instead, change the files, or
  [record it](#recording-what-is-there).

### Recording what is there

`tofa refresh` records in the state what is there, whatever is declared, and changes nothing
else. What was changed outside of tofa is no longer told as a drift, and what is gone is no
longer managed. The next `plan` still compares it with the declaration: `apply` puts back
what is declared.

```bash
tofa plan -refresh-only    # show what would be recorded
tofa apply -refresh-only   # record it, once confirmed
tofa refresh                # record it without asking
```

The content that was found is not kept, only its sum: it was never applied. The former state is
[copied](#copying-the-state) first. The outputs stay those of the last `apply`, unlike those of
`tofu refresh`. A `plan` reads what is there each time, so it does not need it.

With `-refresh=false`, `plan`, `apply` and `destroy` read nothing of what is managed and take the state for it. It
is faster, and it does not see what changed outside of `tofa`: the end of the plan says it. The machines are still
reached, and what the state does not have is still read. Before each change on a machine, `apply` checks what it
finds there, and refuses to replace what the state does not have: plan again without the option. The objects of
the providers have no such check.

### Graph

`tofa graph` writes what depends on what, in the DOT language, which
[Graphviz](https://graphviz.org) draws:

```bash
tofa graph | dot -Tsvg >graph.svg
tofa graph -type=plan-destroy | dot -Tsvg >removal.svg
```

- An arrow goes from what waits to what it waits for, and what comes first is on
  the left.
- The hosts, the resources, the actions, the providers, the data sources, the
  tunnels and the remote states are there, each one with its shape, and each
  instance of a [loop](#loops) on its own. The variables, the local values and the
  outputs are not: what uses them has an arrow to what they come from.
- A [module](#modules) has a frame, and a node with its name that comes after all
  of it, as what uses the module does. So does a unit of a [stack](#stacks);
  `-unit` draws one only.
- As `validate`, it reaches no host and needs no value for the variables, but the
  providers must be installed. The instances that depend on a variable without value
  are drawn as one, `[?]`.
- `-type=plan-destroy` draws the removal of what the state has, where a resource waits for
  those that depend on it. `-type=plan-refresh-only` draws what the state has. They read the state, and no host.
- `-plan=FILE` draws the changes of a [saved plan](#saved-plan), or all that it looked at with `-type=plan`. What
  is only removed has no arrow there.
- The changes of a machine are also made one by one, which the graph does not show.
- The names are shown, with the keys of the loops, and no other value. A cycle is an
  error, which names what is in it.

### Errors, warnings and progress

These options of `tofu` go with every command:

| Option | What it does |
|---|---|
| `-compact-warnings` | shows the summary alone of the warnings, unless there is an error |
| `-consolidate-warnings=false` | shows all the warnings that have the same summary, and not the first one only |
| `-consolidate-errors` | shows only the first of the errors that have the same summary |
| `-concise` | does not show what only tells that the work goes on, such as each change that is done |
| `-deprecation=module:all` | changes nothing: `tofa` has no warning about what is deprecated |

### Colors

On a terminal, `tofa` shows in color what each change does, the lines of the
contents that change, the errors and the warnings. The colors only repeat what the
text tells. They are left out:

- of what goes to a file or to another program, such as the log of most CIs: the
  output and the errors are considered apart;
- with `-no-color`, before or after the name of the command;
- when the environment variable [`NO_COLOR`](https://no-color.org) is not empty,
  which is enough for all the commands of a CI, or when `TERM` is `dumb`.

`tofa show -json`, `tofa output`, `tofa docs`, `tofa graph`, what `tofa discover`
declares and `-json` never have any in what they give. A saved plan is kept
without colors, and `tofa show` adds them.

### Saved plan

`tofa plan -out=web.plan` saves the plan, to review it and apply it later or
from another computer:

```bash
tofa plan -out=web.plan
tofa show web.plan          # what plan showed
tofa show -json web.plan   # the same for another program
tofa apply web.plan
```

The [JSON of a plan](#json-of-a-plan) is described with the others.

The file holds the configuration, with its modules, the remote ones too, and the files that it reads,
the values of the variables, the versions of the providers and the outputs of the
other states. `apply` uses them, even if the configuration has changed since, and
asks nothing. It takes neither `-var` nor `-var-file`.

`apply` makes the plan again from the file, and refuses to change anything when:

- the state changed since: another `apply` was done;
- a machine, or an object of a provider, is no longer as it was: the message tells
  which changes differ.

The file is encrypted with the key of the state, which is needed to show it and to
apply it. When the configuration keeps its [state in clear](#state-in-clear), the
file is in clear too, with the values of the sensitive variables, and `plan` tells it:
delete it once it is applied. As anyone can write such a file, with the directory
that it wants, `apply` and `init` refuse it unless they run in the directory of its
configuration, or of its stack, which still has `encrypted = false`. Another directory is
chosen in the same way for both: `tofa -chdir=web plan -out=web.plan`, then `tofa -chdir=web apply web.plan`.

Run `apply` in the directory where `plan` was run, or in the same
one on another computer. A directory without any configuration is refused, and a state that is
on the first computer is not on the other one. If the
providers are not installed there, `tofa init -plan=web.plan` installs those of the
plan. A provider given by its path is not in the file.

`-out` replaces a former plan, and no other file.

`tofa plan -destroy` shows what `destroy` removes, and changes nothing. With `-out`,
the removal is saved as any other plan, and `tofa apply` makes it:

```bash
tofa plan -destroy -out=removal.plan
tofa show removal.plan
tofa apply removal.plan
```

`tofa apply -destroy` is `tofa destroy`, under the form that `tofu` also has. It is the same
command: a [stack](#stacks) is removed backwards, and the history names it `destroy`. With a saved plan, it is
refused.

What has [`prevent_destroy`](#protected-objects) stops `plan`, and nothing is saved.

### Saved plan of a stack

Without `-unit`, `plan -out` saves the plans of all the units of a
[stack](#stacks) in one file, and `show` and `apply` take it as any other plan:

```bash
tofa -chdir=live/prod plan -out=prod.plan
tofa -chdir=live/prod show prod.plan
tofa -chdir=live/prod apply prod.plan
```

`apply` only makes the changes that the plan showed. So a unit is not planned, and the
plan tells why, when:

- a unit that it depends on was never applied;
- it reads an output that the plan of another unit changes, or may change;
- it depends on a unit that is not planned.

With `-destroy`, a unit is also not planned when one that needs it is not. `apply`
leaves these units as they are and names them at the end: make another plan then, as
many times as there are such steps.

`apply` first checks the state of every unit, planned or not, and does nothing at all
when one of them changed. Then, just before the changes of each unit, it makes its plan
again and refuses it when it is not the same, or when the outputs that it reads are not
those of the plan. The units that depend on a refused one are not started; what the
others did stays, and the rest needs a new plan. This happens when a unit changes, on a
machine, something that a next one manages or looks at.

The whole file is applied: `apply` takes no `-unit` with it.

### Saved plan in a CI

A CI can make a plan, have it reviewed, then apply this one and no other. The state is
[in a bucket](#state-in-a-bucket), and each job checks the repository out and starts from the same
directory of it.

```bash
# Before each job: the key of the state, from a secret of the CI, in a file out of the repository.
secrets=$(mktemp -d)
(umask 077 && printf '%s\n' "$STATE_KEY" >"$secrets/key.txt")
unset STATE_KEY
export TOFA_KEY_FILE=$secrets/key.txt

# The job that plans. Keep web.plan, and show the two others to who reviews.
tofa -chdir=live/web init
tofa -chdir=live/web plan -out=web.plan
tofa -chdir=live/web show web.plan >web.txt
tofa -chdir=live/web show -json web.plan >web.json

# The job that applies, once somebody has agreed.
made=$(tofa -chdir=live/web show -json web.plan | jq -r .made_at)
[ $(($(date +%s) - $(date -d "$made" +%s))) -lt 86400 ] || { echo "this plan is too old"; exit 1; }
tofa -chdir=live/web init -plan=web.plan
TOFA_ACTOR="deploy $JOB_URL" tofa -chdir=live/web apply web.plan
```

- **What is reviewed is what is done.** The changes come from the file of the plan, and not from
  the repository, which may have changed since. `apply` makes the plan again and refuses it, with
  the exit code 1 and nothing changed, when the state, a machine or an object is no longer the same.
  Nothing else is needed against two merges at the same time: the second plan is refused, and is
  to be made again. A plan is applied once.
- **A plan has no end of its own**: it is right as long as nothing changed. `made_at` tells its
  age, for a CI that wants a limit as above.
- **Secret**: the key of the state, the credentials of the bucket and of the providers, and the SSH
  key or [certificate](#certificates-and-jump-hosts). Give them to these jobs only. Without the
  key, `web.plan` is encrypted and shows nothing. With [`encrypted = false`](#state-in-clear), it
  holds the secrets in clear: do not keep it as an artifact.
- **Not secret, but not public either**: `web.txt` and `web.json`. The sensitive values are hidden,
  but the addresses, the paths and the contents of the files are there.
- **To plan is to run the repository**, its providers and what it reads, with all these secrets: do
  not plan the change of somebody whom you would not let apply it.
- Without a file where `TOFA_KEY_FILE` tells, a state that exists cannot be read, and a first
  `plan -out` or `apply` creates a new key there, which would be lost with the job. Create the
  key once with `age-keygen -pq`, or take the one that the first `apply` made on your computer.
- With `-detailed-exitcode`, `plan` tells whether there is [something to
  review](#changes-in-the-exit-code).
- Each `apply` is in the [history](#history-of-the-changes), with the name that `TOFA_ACTOR` gives,
  and the commit and the date of the plan.

### State

By default, the state is kept in `.tofa/`, next to the configuration, and is locked
during an `apply`. It holds the address of the hosts, the attributes of the
resources and the SHA-256 sums of their contents. The last ten contents applied
for each resource are saved beside it. `tofa show -json` shows it, [as JSON](#json-of-the-state).

By default, all of it is encrypted with [age](https://age-encryption.org/). The key is in
`tofa/key.txt` in the configuration directory of the user
(`~/.config` on Linux), or in the file named by `TOFA_KEY_FILE`. The
first `apply` creates it. **Keep a copy of the key: without it, the state cannot
be read.** The file has the format of `age-keygen`. When it holds several keys,
each one can read the state.

A state that an older version saved in clear is encrypted by the next `apply`.

### Looking at the state

`tofa show` writes the state for a person: the attributes of the resources as they were last
applied, then the outputs. `tofa show FILE` is for a [saved plan](#saved-plan). The sensitive
values are hidden. `tofa show -json` writes the same for another program. `tofa state list -id=ID` finds what has an
attribute `id`.

`tofa state list` writes the addresses of all that is managed, one on each line. With
addresses, it lists what they name: a resource with its instances, all that a module
has, or what is on a host.

```bash
tofa state list
tofa state list module.web 'file.motd["web1"]' host.db1
```

`tofa state show ADDRESS` shows the attributes of a resource as they were last applied, and
what it depends on. The sensitive values are hidden, also with `-json`, unless `-show-sensitive` is given.

### Copying the state

`tofa state pull` writes the whole state as it is kept, encrypted unless the configuration
[keeps it in clear](#state-in-clear), wherever it is:

```bash
tofa state pull >copy.age
tofa state push copy.age
```

`tofa state push` replaces the state by such a copy, or by one in clear. It refuses a state
that is older than the one that is there, or the one of something else; `-force` replaces
it all the same. A plan that was saved before is then refused. It is not `tofa push`, which
sends the state that a former command could not send to its bucket.

The commands that change the state by hand first copy it in `.tofa/backups/`, on this
computer even when the state is in a bucket, and tell how to put it back. The last ten
copies are kept, encrypted as the state. A copy that was made in clear stays in clear.

### History of the changes

`tofa history` shows who changed the state, when, and what was done, the last command first:

```text
42  2026-12-30 14:03:11 +0100  apply: failed
  by deploy 481 (runner@ci-7)
  commit 2a6c198f0f0d6c3e1f3b8f2f4f1a7f0f5a7c9d10
  plan saved on 2026-12-30 13:50:02 +0100
  state 107 to 109
  file.motd on web1: update, done
  disk.data on web2: update, erases a disk, failed
  file.list on web2: create, not made
```

```bash
tofa history -last=100
tofa -chdir=live/prod history -unit=web
# Who changed file.motd?
tofa history -json -last=500 | jq -r '.entries[]
  | select(any(.changes[]; .address == "file.motd")) | [.started_at, .actor // .account, .command] | @tsv'
```

- Each command that changes the state is there: `apply`, `destroy`, `run`, `refresh`, `import`,
  `taint`, `untaint`, `init -migrate-state`, and `state mv`, `rm`, `push` and `replace-provider`. One
  that has nothing to do, or that is refused before its first change, is not.
- The history has the addresses, the hosts, the actions and their results. It never has a value, a
  content, the text of an error, nor the options of the command, as they may hold a secret: only the
  addresses that `-replace` and `-target` give.
- A `failed` change may be done in part. `not made` means that it was not started. What was
  [set aside](#machines-that-cannot-be-reached) is not a change, and is not there.
- **It is declared, not proved.** The user, the name of the computer and the time are those that the
  computer gives. `TOFA_ACTOR` gives a name to add, of one line and at most 200 characters, such as
  the person or the job for which a CI runs: whoever can run `tofa` can write any name there. When
  the state is encrypted, only the owners of its key can write an entry, but all of them can, and
  whoever can write in the bucket can delete some. For a proof, use the logs of the bucket and of the CI.
- The commit is the one of git that the configuration was at or, for a [saved plan](#saved-plan),
  the one that it was at when the plan was made. `tofa` reads it in the files of the repository,
  and runs neither `git` nor anything that the repository names. It does not tell that files had
  changes that were not committed.
- Each unit of a [stack](#stacks) and each [workspace](#workspaces) has its own history. It is next to the state, in `history/`, also in a bucket, and encrypted as the state is.
  `tofa init -migrate-state` moves it too, `tofa workspace delete` deletes it, and `tofa state pull` does not
  have it. The last 500 commands are kept.
- An entry is written before the first change, or nothing is changed. A command that is killed
  leaves it without an end: its changes whose result is not known may be done or not, and the next
  `tofa plan` tells. The results are saved every ten seconds at most. When the network is lost, the
  entry waits with the state, and `tofa push` sends both.
- Reading it takes no lock. An entry that cannot be read is an error, and the others are still shown.
- An older `tofa` still reads and writes the state, but does not write its history: `tofa history`
  tells when the state changed in the meantime. The history starts with the first command of a
  version that has it.

### Changing the state by hand

These commands change the state only: they reach no machine and no provider. A `moved` or a
`removed` block does the same for everyone who uses the configuration, and is planned
first. `-dry-run` only tells what would be done.

`tofa state rm` stops managing what each address names, as `tofa state list` does, or
nothing when one of them names nothing.

`tofa state mv` gives another address to a resource with all its instances, to one
instance, to an action or to a module. What depends on it follows. The type stays the same,
and an address that is already in the state is refused.

```bash
tofa state mv file.motd file.welcome
tofa state mv file.motd 'file.motd["web1"]'
tofa state mv module.web module.site
```

`tofa state replace-provider FROM TO` gives the objects of a provider to another one, once
confirmed. The state has the names of the `providers` block, such as `random`, where the one
of `tofu` has addresses: when only the address of a provider changes, change the block and
run `tofa init`.

### Replacing an object

`tofa taint ADDRESS` makes the next `apply` replace an object, although nothing changed in
its declaration: a machine that no longer answers, or a file to write again. `tofa untaint`
takes it back, and also keeps an object of a provider whose creation failed. Only the state
is changed, after a copy of it.

```bash
tofa taint 'file.motd["web1"]'
```

The object is replaced as with `replace_triggered_by`: it is deleted then made again, or the
other way around with `create_before_destroy` for an object of a provider. `prevent_destroy`
is respected, and an object that was there before `tofa` managed it is refused. An action
has no object: `tofa run` does it again. With `-allow-missing`, an address that nothing has is only a warning.

`-replace=ADDRESS` does the same in one command, and keeps nothing in the state: a plan that
is refused, or only shown, leaves no trace.

```bash
tofa plan -replace='file.motd["web1"]'
tofa apply -replace=test_server.web -replace=file.motd
```

- The address is the one of a resource, or of one instance when it has several. One that is
  neither in the configuration nor in the state is an error, unlike with `tofu`, as is one that is
  no longer declared or that `-host` and `-label` leave out. What is declared and not made yet is
  made.
- If the apply stops before the replacement, ask for it again: only `tofa taint` is kept.
- A [saved plan](#saved-plan) keeps what it replaces, and `apply` takes no `-replace` with it. For a
  [stack](#stacks), it needs `-unit`.

### Workspaces

A configuration can have several states, one for each workspace:

```sh
tofa workspace new staging                     # create it and select it
tofa apply -var env=staging                   # work on its state
tofa workspace list                            # the selected one has a star
tofa workspace select default                  # go back
tofa workspace select -or-create review-12    # select it, or create it first
TOFA_WORKSPACE=staging tofa output             # for one command
tofa workspace delete staging
```

The default workspace is the state that a configuration has without workspaces. The state of
another one is in `.tofa/workspaces/NAME/`, or under `PATH/workspaces/NAME` in a bucket. The
selection stays on the computer. `plan` and `apply` tell which workspace they work on when it is
not the default one, and a saved plan is applied to the workspace it was made for. A name that
does not exist is an error, except for `select -or-create`, which then does the same as `new` and
tells it. When the workspaces of a bucket cannot be listed, it creates nothing.

All the workspaces have the same hosts and the same resources: give other values to the
variables, or two workspaces manage the same file of the same machine, and each one undoes what
the other did. The expressions do not know the name of the workspace.

`tofa workspace delete` refuses a workspace that still manages something. With `-force`, what it
manages stays as it is, and its last state is kept in `.tofa/deleted/`: `tofa state push` puts it
in a new workspace. A [remote state](#outputs-of-another-configuration) reads the default
workspace of a directory; for another one in a bucket, give its path. `tofa init -migrate-state` moves the
selected workspace only. A [stack](#stacks) has no workspaces: its units have a state each.

### State in clear

`encrypted = false` keeps the state in clear, on this computer:

```hcl
state "local" {
  encrypted = false
}
```

or in a bucket, as another argument of its [`state "s3"` block](#state-in-a-bucket).
It is a constant: neither a variable, an option nor the environment changes it.

No key is needed nor created. The state is `state.json`, indented, and each content
is in `contents/`, as it is, under its SHA-256 sum. The lock of a bucket, what waits
in `.tofa/unsent/` and the [saved plans](#saved-plan) are in clear too.

**The state holds secrets**: the sensitive values, the contents of the files and what
the providers keep. `tofa` still hides them on the screen, and only the owner of the
files can read them, but:

- do not commit `.tofa/`: put it in `.gitignore`;
- whoever can read the bucket reads the secrets, and whoever can write in it can
  change the state without being noticed, which decides what the next `apply` changes
  or deletes. With encryption, `tofa` refuses a state that was changed without the key.

**Changing it.** Add or remove `encrypted = false`: `plan` tells that the form of the
state will change, and the next `apply` changes it, with all the contents, even when
there is nothing else to do. It asks before it writes in clear what was encrypted.
An encrypted state needs its key for this, and no longer after. `state rm` and
`import` change the form too, and tell it; `tofa init -migrate-state` does it at once. The former
files are deleted once the new ones are there, but the copies that exist elsewhere,
such as the versions that a bucket keeps, stay as they were: once the state is
encrypted, change the secrets that were in clear.

A configuration without `encrypted = false` refuses a state in clear that it finds in
a bucket, unless this computer left it there: someone could have put it in place of the
encrypted one. If it is yours, `tofa init -migrate-state` encrypts it.

### State in a bucket

Several computers share a state when it is in a bucket that speaks S3:

```hcl
state "s3" {
  bucket   = "my-states"
  path     = "web/prod"
  region   = "eu-west-3"
  endpoint = "https://s3.example.org"
}
```

`path` starts the names of the objects: each configuration has its own. Without
`endpoint`, the bucket is one of AWS. The block is read before anything has a
value: it only holds constants, and no secret. The credentials are those of the AWS tools: the
variables `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN`,
or the profile `AWS_PROFILE` of `~/.aws/config` and `~/.aws/credentials`. They
need the rights to list the bucket, and to read, write and delete the objects
of the path.

Unless the block has [`encrypted = false`](#state-in-clear), the state, the
contents and the lock are encrypted on the computer, with the same key as a local
state, which every computer needs. The bucket sees neither their content nor their
sums, only the number, the sizes and the dates of the objects.

**The lock.** `apply`, `destroy`, `run` and `state rm` lock the state. Another
command is told who holds the lock and since when. A command that is
interrupted frees its lock; one that is killed leaves it, and `tofa force-unlock ID`
removes it, once confirmed or with `-force`. Check first that the command no longer runs: one that has lost its
lock stops before its next change, and never replaces the state of another.

The lock needs a server that checks the conditions of the writes
(`If-None-Match` and `If-Match`). tofa tries them each time it locks a state, and
refuses a server that ignores them. It cannot see a server made of several
nodes that only checks them on each node: ask its documentation.

**A lost network.** A change whose state cannot be sent stops the command. The
state is kept, encrypted as in the bucket, in `.tofa/unsent/`, and the bucket stays locked.
`tofa push` sends it once the bucket answers, unless another command changed the
state in the meantime. The other commands refuse to work before that.

`-lock-timeout=DURATION` waits for the lock that another command holds, `30s` or `5m`, instead of failing at
once. `-lock=false` takes no lock: use it only when nobody else can change the state, as one of two commands
that do it together loses what it did. A state in a bucket is still never replaced when it is no longer the one
that was read. The commands that change the state have both; `plan` and `console` lock nothing.

**Moving a state.** Add, change or remove the `state` block, then run `tofa init
-migrate-state`: once confirmed, it moves the state from where the last command had it. `-force-copy` does it
without asking. It never
replaces another state, and deletes the former one only once the new one has
been read back. Until then, the other commands refuse to run. They only know the
former place on a computer that already used it: run it there.

`tofa init` alone refuses to go on while the state has to be moved. `tofa init -reconfigure` starts with the
state that is in the new place, and leaves the former one where it is: nothing manages any more what only that
one has. `-backend=false` installs the providers without looking at the state.

### Secrets

A variable with `sensitive = true` is never shown, nor is what is computed from
it, unless an output is asked by its name or as JSON:

```hcl
variable "password" {
  type      = string
  sensitive = true
}

resource "file" "database" {
  host       = host.web1
  path       = "/etc/app/database.conf"
  content    = "password = ${var.password}\n"
  privileged = true
}
```

Give its value in the environment, as an option can be seen by the other users
of the computer: `TOFA_VAR_password`. Only the content of a file and a
sensitive output can use a sensitive value. The plan then tells that the content changes, without a
difference or a sum. The file on the machine is in clear: without a `mode`, only
its owner can read it.

`-show-sensitive` shows these values, with `plan`, `apply`, `destroy`, `refresh`, `console`, `output`, `show` and
`state show`: they then stay in the terminal, and in the logs of a CI. The JSON of a plan and a saved plan never
have them.

`nonsensitive` removes this protection: its result is visible in the plan and in
the outputs. Only call it on what holds no secret, such as
`nonsensitive(length(split("", var.password)) > 12)`. In a list or an object, the
elements that are sensitive themselves stay so.

## Logs

`TOFA_LOG` shows in detail what `tofa` does, to understand a problem. Its values are,
from the most to the least detailed, `trace`, `debug`, `info`, `warn` and `error`; `off`
is the default. It is the level of the logs of `tofa` and of those of the providers;
`TOFA_LOG_CORE` and `TOFA_LOG_PROVIDER` give another one to either.

```bash
TOFA_LOG=debug tofa plan
TOFA_LOG_PROVIDER=trace tofa plan   # the providers only
TOFA_LOG=trace TOFA_LOG_FILE=tofa.log tofa apply
```

- `info` has the main steps: the command, the state that is locked, read and written,
  the machines and the providers that are reached, and each change, with their
  duration. `debug` adds the commands of `ssh` and of `git`, the requests to the agents,
  to the providers and to the bucket of the state, and the downloads. `trace` adds the
  order of the graph and the start of each request, which tells what does not answer.
  `warn` and `error` only have logs of the providers: `tofa` always shows its own errors.
- The logs go to the error output, or to the file that `TOFA_LOG_FILE` names. Each
  command adds its own at the end of this file. A new file can only be read by its user; one
  that exists keeps its permissions. This variable alone asks for no log.
- `TOFA_LOG_FORMAT=json` writes each log as a JSON object on one line, for another
  program. The messages and the names in it can change from one version to the next.
- `tofa` refuses to run with an unknown value of these variables, or when it cannot open
  the file.

The logs of `tofa` have names and no value: the addresses of the resources, the hosts, the paths
on the machines, the types, the URLs without their query. They have neither the
sensitive values, the contents of the files and of the state, the keys, the options of the command nor the ID
given to `import`. The errors in them are those that a command can show. Read a
log before you publish it: these names may be private too.

**The logs of the providers can hold secrets.** `tofa` writes them as they come, except for the
control characters, and cannot tell what is sensitive in them. Some providers log their requests to
an API from the level `debug`, with passwords or tokens. Do not publish such a log,
and delete it once it is read, or use `TOFA_LOG_CORE` alone.

Each log tells whether it comes from `tofa` or from a provider, in `from`, then which
provider, and which `machine` when it does not run on this computer. What a provider
adds to its message is in `fields`. A provider starts with the
variable `TF_LOG`, which it knows, set to the level, unless the environment of this
computer already has it. This also applies to a [provider on a
machine](#providers-on-a-machine): `tofa` gives it this variable, and its logs come back
through the SSH connection. They are written by the machine, which can put
anything in them.

## Differences from tofu

The commands, their arguments and their options are those of `tofu` 1.13, with one dash or two.
A test compares them. The help shows apart what `tofu` does not have.

An option that has nothing to act on is accepted, and the help of the command says that it changes
nothing. These ones are refused, with the reason:

| Option | Reason |
| --- | --- |
| `init -lock=false` | a state is only moved under its lock |
| `init -backend-config` | the `state` block has all that tells where the state is |
| `init -plugin-dir`, `providers lock -fs-mirror`, `-net-mirror` and `-oci-mirror` | a provider is only installed with a signature, which these mirrors do not have: see [the copies](#providers) that `providers mirror` makes |
| `import -config` | the configuration also tells where the state is: `-chdir` chooses it |
| `-lint` | there are no rules to choose: all the warnings are always shown |
| `plan -generate-config-out` | there is no `import` block: see [`discover`](#existing-machines) |
| `console -json` and `-json-into` | it answers with values: `jsonencode` writes one as JSON |
| `destroy -refresh-only`, `destroy -destroy`, `destroy PLAN` | `destroy` does one thing: `apply` takes the plan that `plan -destroy` saved |
| `-state`, `-state-out`, `-backup`, `-backup-out` | the state is encrypted in `.tofa` or in a bucket: `state pull` and `state push` read and write it |

What the same options do differently:

- `plan -json` and `show -json FILE` write one document, not lines, and never a sensitive value.
- `-refresh=false` plans from the state, but `apply` still looks at each object before it changes it.
- An address that `-target`, `-exclude` or `state rm -dry-run` does not find is an error.
- `test` fails when there is no test to run, or when `-filter` names no file of tests.
- `graph -type=apply` needs `-plan=FILE`.
- `show PATH` shows a saved plan only; `show -state` shows the state.
- The files that give values by themselves are `tofa.tfvars` and `*.auto.tfvars`, with their `.json`
  forms. `terraform.tfvars` is not read.
- `TF_CLI_ARGS` is not read.

## Manual pages

`tofa` has a manual page, `tofa(1)`, with the variables of the environment and the
files, and each command has its own, such as `tofa-plan(1)`. They are in the
directory `man` of the [release archives](#release-archives), or `make man` writes
them there:

```bash
man -l man/tofa-plan.1                 # read one where it is
install -Dm644 -t ~/.local/share/man/man1 man/*.1   # install them for this user
man tofa-plan
```

The help and the pages have the same source, `internal/cli/commands.go`, and the tests
fail when an option of a command is not there.

## Shell completion

`tofa completion bash`, `zsh` or `fish` writes a script that completes the commands, their
options, the platforms, and the files or the directories where one is expected. It only
writes on the standard output: put the script where the shell looks for it.

For bash, with the package `bash-completion`, or from `~/.bashrc` without it:

```bash
mkdir -p ~/.local/share/bash-completion/completions
tofa completion bash >~/.local/share/bash-completion/completions/tofa

source <(tofa completion bash)   # in ~/.bashrc, bash 4 or later
```

For zsh, in a directory of `fpath`, which `~/.zshrc` names before `compinit`:

```zsh
mkdir -p ~/.zfunc
tofa completion zsh >~/.zfunc/_tofa

fpath=(~/.zfunc $fpath)          # in ~/.zshrc
autoload -Uz compinit && compinit
```

For fish:

```fish
mkdir -p ~/.config/fish/completions
tofa completion fish >~/.config/fish/completions/tofa.fish
```

`tofa -install-autocomplete` does it in one command: it adds a line at the end of `~/.bashrc`, of
`~/.zshrc` and of the `config.fish` of fish, for those that exist. The line runs
`tofa completion` when the shell starts, so that it follows the updates.
`tofa -uninstall-autocomplete` removes this line and nothing else.

- A script in a file holds the commands of the version that wrote it: write it again after an update.
  It never runs `tofa`, so that a completion reaches nothing, needs no key and changes
  nothing.
- The options are proposed after a `-`, and where `tofa` accepts them: before the
  arguments for most of the commands.
- The names of the resources, of the units and of the workspaces are not completed. After
  `-chdir`, neither are the paths, which start from another directory.
- The scripts are also in the directory `completions` of the
  [release archives](#release-archives), and `make completions` writes them there.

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

The lab runs machines of several distributions on their own libvirt network. It is
described in `lab/` with [OpenTofu](https://opentofu.org/).

```bash
make lab-up        # create or start the machines, wait for SSH
make lab-status    # state, address and SSH access of the machines
make lab-plan      # show what lab/config changes on the machines
make lab-apply     # apply lab/config on the machines, without asking
make lab-remove    # remove from the machines what lab/config manages
make lab-down      # stop the machines, keep their disks
make lab-destroy   # delete the machines, their disks and the network
```

It requires `virsh`, `jq`, `curl` and OpenSSH, and an account allowed to use
`qemu:///system` with KVM and UEFI firmware (OVMF). OpenTofu is installed by
`make prepare`, which `lab-up` and `lab-destroy` run first: the pinned version
goes into `.bin/`, once its SHA-256 sum is checked. The first start also
downloads the pinned images, about 3 GB, and checks their sums.

| Machine | Address | Distribution |
| --- | --- | --- |
| `node1` | `10.36.10.11` | Debian 13 |
| `node2` | `10.36.10.12` | Debian 13 |
| `centos` | `10.36.10.13` | CentOS Stream 10 |
| `arch` | `10.36.10.14` | Arch Linux |
| `bastion` | `10.36.10.20` | Debian 13 |
| `server1` | `10.36.10.21` | Debian 13 |
| `server2` | `10.36.10.22` | Debian 13 |
| `server3` | `10.36.10.23` | Debian 13 |

The three servers refuse the SSH connections that do not come from the bastion. The
SSH configuration of the lab goes through it, with `ProxyJump`, and so does `tofa`.
Together, the machines can use 11 GB of memory.

`lab/config/` is a tofa configuration to try the command on real
machines. `lab-plan` and `lab-apply` run the built command on it, and reach the
machines over SSH. The state is in `lab/config/.tofa/`. To see a drift,
change a file by hand, then run `make lab-plan` again.

`lab/cluster/` is another one, a Kubernetes cluster of the three servers with the
modules [k3s](examples/modules/k3s/README.md) and
[cilium](examples/modules/cilium/README.md). `LAB_CONFIG` names it:

```bash
make lab-apply LAB_CONFIG=cluster
ssh -F ~/.local/state/tofa-lab/ssh_config server1 sudo k3s kubectl get nodes
make lab-remove LAB_CONFIG=cluster
```

OpenTofu keeps its state, and the lab its SSH keys and configuration, in
`~/.local/state/tofa-lab`. The `lab` user can use `sudo` without a
password:

```bash
ssh -F ~/.local/state/tofa-lab/ssh_config node1
```

The number of machines, their distribution and size, the network range and the DNS resolvers
are variables of `lab/variables.tf`; override them in
`lab/terraform.tfvars`, which git ignores.

## Release archives

```bash
make snapshot   # dist/: one archive per platform and their SHA-256 sums
```

[GoReleaser](https://goreleaser.com/) builds what a release ships, for
the current commit and without publishing anything.

Each archive has a file `THIRD_PARTY_LICENSES`: the code of others that its
`tofa`, and the agents inside it, contain, with the version, the licences and
notices of each component, and the address of its source code. The build stops
when a licence is missing or was not accepted yet; see
[CONTRIBUTING.md](CONTRIBUTING.md#licences-of-the-dependencies).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE), except the protocols of the providers, in
`internal/provider/tfplugin5` and `internal/provider/tfplugin6`: they come from
Terraform, under the [MPL-2.0](internal/provider/tfplugin5/LICENSE).
