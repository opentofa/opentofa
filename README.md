# opentofa

[![ci](https://github.com/opentofa/opentofa/actions/workflows/ci.yml/badge.svg)](https://github.com/opentofa/opentofa/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/opentofa/opentofa)](https://github.com/opentofa/opentofa/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Declarative configuration management in HCL, with plans, state and providers.

opentofa is the project, `tofa` its command.

## Usage

```bash
tofa -version  # show the version
tofa -help     # show the options
```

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
