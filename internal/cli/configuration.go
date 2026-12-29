// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/state"
)

// source is the configuration a command works on.
type source struct {
	dir string
	// inputs are the values given to the variables.
	inputs map[string]string
	// sshConfig is the configuration file given to ssh.
	sshConfig string
}

func (s source) load(engine config.Engine) (*config.Config, hcl.Diagnostics) {
	return config.Load(s.dir, s.inputs, engine)
}

// parse parses the options of a command. The command ends with the code when ok is false.
func parse(flags *flagSet, args []string, stdout, stderr io.Writer) (code int, ok bool) {
	switch err := flags.parse(args); {
	case errors.Is(err, errHelp):
		return printTo(stdout, usage), false
	case err != nil:
		return usageError(stderr, err.Error()), false
	}
	return ExitOK, true
}

// parseSource parses the options of a command that works on the configuration of the
// working directory and takes no argument. The command ends with the exit code when ok is
// false.
func parseSource(flags *flagSet, args []string, stdout, stderr io.Writer) (from source, code int, ok bool) {
	addSource(flags, &from)
	code, ok = parseArguments(flags, args, 0, 0, "", stdout, stderr)
	return from, code, ok
}

// parseArguments parses the options of a command that takes between least and most
// arguments.
func parseArguments(flags *flagSet, args []string, least, most int, missing string, stdout, stderr io.Writer) (code int, ok bool) {
	switch code, ok = parse(flags, args, stdout, stderr); {
	case !ok:
		return code, false
	case flags.NArg() < least:
		return usageError(stderr, missing), false
	case flags.NArg() > most:
		return unexpected(flags, flags.Arg(most), stderr), false
	}
	return ExitOK, true
}

// addSource adds the options that tell which configuration a command works on.
func addSource(flags *flagSet, from *source) {
	*from = source{dir: ".", inputs: map[string]string{}}
	flags.Func("var", func(text string) error {
		name, value, ok := strings.Cut(text, "=")
		if !ok || name == "" {
			return errors.New("a variable is given as NAME=VALUE")
		}
		from.inputs[name] = value
		return nil
	})
}

// addSSHConfig adds the option of the commands that reach the hosts.
func addSSHConfig(flags *flagSet) *string { return flags.String("ssh-config") }

// store returns the store of the state of a configuration, and the file of its
// key.
func store(dir string) (*state.Store, string, error) {
	key := os.Getenv("TOFA_KEY_FILE")
	if key == "" {
		home, err := os.UserConfigDir()
		if err != nil {
			return nil, "", err
		}
		key = filepath.Join(home, "tofa", "key.txt")
	}
	return state.NewStore(dir, key), key, nil
}

// warnNewKey tells that the key of the states was created: losing it loses
// them.
func warnNewKey(stderr io.Writer, saved *state.Store, key string) {
	if saved.KeyCreated {
		_, _ = fmt.Fprintf(stderr, "The state is encrypted with a new key, %s.\nKeep a copy of it: without it, the state cannot be read.\n", key)
	}
}

// report writes the diagnostics with the source they point to, and returns
// the exit code.
func report(stderr io.Writer, configuration *config.Config, diags hcl.Diagnostics) int {
	if err := hcl.NewDiagnosticTextWriter(stderr, configuration.Files, 80, false).WriteDiagnostics(diags); err != nil {
		return ExitError
	}
	if diags.HasErrors() {
		return ExitError
	}
	return ExitOK
}
