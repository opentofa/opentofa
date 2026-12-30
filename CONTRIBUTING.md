# Contributing to opentofa

Thanks for taking the time to contribute. This document is the short version
of how to propose a change and what the project expects in return.

## Code of Conduct

Participation in this project is governed by the
[Code of Conduct](CODE_OF_CONDUCT.md). By contributing you agree to abide by
its terms.

## Development setup

You need [Go](https://go.dev/) 1.27 or later, `make` and `git`, whose
`git http-backend` the tests run.

```bash
git clone https://github.com/opentofa/opentofa.git
cd opentofa
make build
```

## Quality gates

Before pushing, make sure your code passes the same gates the `ci` workflow
runs:

```bash
make format-check lint test build snapshot
uv tool run multicz validate --strict
```

A change of the command comes with its tests and its documentation.

## Commit messages

Commit messages MUST follow
[Conventional Commits](https://www.conventionalcommits.org/). They drive the
version bump and CHANGELOG computed by
[multicz](https://github.com/goabonga/multicz).

| Type | Effect on version | Use it for |
| --- | --- | --- |
| `feat` | minor | new capability |
| `fix` | patch | bug fix |
| `perf` | patch | performance improvement |
| `revert` | patch | revert of a previous commit |
| `refactor`, `docs`, `test`, `chore`, `ci`, `build`, `style` | none | maintenance |

Only commits that touch the tracked paths (`cmd/**`, `internal/**`,
`go.mod`) trigger a release. Do not append `Co-Authored-By` trailers.
Commits must be signed: add the `resign` label to a pull request to have
its commits re-signed.

## Dependencies

A module is added in the commit that first imports it, with `go get` then
`go mod tidy`. The development tools (golangci-lint, GoReleaser, Buf and
the generators it runs) each have their own module under `tools/`, so that
their dependencies neither conflict nor reach the command.
`make generate` writes the code of the protocol of the providers again,
after a change of its `.proto` file.
Dependabot updates the GitHub Actions, the modules and the tools every
week; the `dependabot-rewrite` workflow turns its commits into signed
Conventional Commits: `ci` for an action, `fix(deps)` for a module compiled
into the command (patch release) and `chore(deps-dev)` for a module only
used by the tests or for a tool (no release).

### Licences of the dependencies

`tools/licenses` writes the file `THIRD_PARTY_LICENSES` of each release archive
from the modules recorded in the program, the licence and notice files of these
modules, and the licences in the comments of the sources that are compiled.
`make snapshot` runs it, without the network once the modules are downloaded.
To see the list of a program:

```bash
make build licenses
bin/licenses bin/tofa bin/THIRD_PARTY_LICENSES
```

It fails when a text is not one of those of `tools/licenses/accepted.go`. Read
the text: if its terms allow a project under the MIT licence to be distributed
with it, add the fingerprint that the message gives and its
[SPDX identifier](https://spdx.org/licenses/); otherwise do not use the module.
Changes of the holder of the copyright, of its years and of the line breaks keep the same
fingerprint.

Code copied into the repository keeps its header, with its
`SPDX-License-Identifier`, in a package of its own that has the text of its
licence in a file `LICENSE`.

## Releasing

Releases are automated. A push to `main` starts a strictly ordered
pipeline: `resign-main` (re-signs unsigned commits), then `ci`, then
`release`, each starting when the previous one completed. The `release`
workflow runs `multicz bump` (signed commit and tag) and creates a draft
GitHub release; it then builds the archives of every platform with
GoReleaser, signs their SHA-256 sums with the GPG key, attaches them and
publishes the release. The archives carry a build provenance attestation,
checked with `gh attestation verify <file> --repo opentofa/opentofa`.
Maintainers do not bump versions or edit the changelog by hand.

## Repository settings

The workflows need the `GH_PAT`, `GPG_PRIVATE_KEY` and `GPG_PASSPHRASE`
repository secrets. The branch ruleset of `.github/rulesets/main.json`
(signed commits, pull requests, required checks) is applied with
`scripts/apply-rulesets.sh`; the labels used by the pipelines (`resign`,
`dependencies`, `github-actions`, `go`) are created with
`scripts/apply-labels.sh`.

GitHub blocks the `pull_request_target` event in public repositories unless a
policy allows it. The `resign` and `dependabot-rewrite` workflows need it to
reach the signing key: the policy of `.github/policies/pull-request-target.json`
allows it for them only, and is applied with `scripts/apply-policies.sh`.

## Reporting bugs and asking for features

Please open a GitHub issue. For security-sensitive reports, follow
[SECURITY.md](SECURITY.md) instead of the public tracker.
