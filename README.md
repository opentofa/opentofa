# opentofa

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
