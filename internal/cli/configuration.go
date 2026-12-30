// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// source is the configuration a command works on.
type source struct {
	dir string
	// home is the directory next to which the state is, empty for dir.
	home string
	// isBase leaves out the workspace that was selected: the state is the one of the
	// default workspace.
	isBase bool
	// unitName is the unit that the command works on, empty for all.
	unitName string
	// stack is set for a unit, whose variables get the values.
	stack  *config.Stack
	unit   *config.Unit
	values map[string]config.Given
	// outputs are those of the units that this one depends on, by the name of the unit.
	outputs map[string]map[string]config.RemoteOutput
	// inputs are the values given to the variables as texts, and values those of the files,
	// or of the stack for a unit. asksValues asks for those that are missing.
	inputs     map[string]string
	asksValues func(missing []*config.Variable) (map[string]string, error)
	// sshConfig is the configuration file given to ssh.
	sshConfig string
	// parallelism is the number of operations at the same time, 0 for the usual
	// ones.
	parallelism int
	// options tell which plan is made.
	options plan.Options
	// group is what the plans of a stack share, nil for one that is made alone, and ask
	// has the unit ask a question when the others do not.
	group *plan.Group
	ask   func(question func() bool) bool
	// asks tells that the changes need a yes.
	asks bool
	// mayForget accepts that a removal leaves objects that nothing manages any more.
	mayForget bool
	// saved is the plan to make again, nil to read the configuration.
	saved *plan.Saved
	// out is the file that gets the plan, empty for none.
	out string
	// trial is the test to apply, nil for the configuration itself.
	trial *trial
	// keep gets the plan as it is kept in a file, nil when nobody wants it.
	keep func(saved *plan.Saved)
	// tests are the files of tests that validate checks too, nil for none.
	tests *testFiles
	// changing is set to true when a plan has changes to make, unless it is nil.
	changing *atomic.Bool
	// halted is set to true when too many machines of a wave failed, unless it is nil: no
	// other unit of a stack starts then.
	halted *atomic.Bool
	// tolerant sets aside the machines that cannot be reached, with what depends on them,
	// instead of failing. gaps knows what the units of a stack left because of them, and
	// aside tells why this unit is left as it is, empty when it is not.
	tolerant bool
	gaps     *gaps
	aside    string
	// several tells that the choice of the hosts is for several units, and unchosen that it
	// has none of this one.
	several, unchosen bool
	// asJSON tells to show the plan as JSON, and nothing else on the output.
	asJSON bool
	// document is the file that gets this JSON, empty for none.
	document string
}

func (s source) load(engine config.Engine) (*config.Config, hcl.Diagnostics) {
	if s.saved != nil {
		return s.saved.Configuration.Load(engine)
	}
	if s.trial != nil {
		return s.trial.load(engine)
	}
	if s.unit != nil {
		configuration, diags := s.stack.Load(s.unit, s.values, s.outputs, engine)
		// The values come from the files of the stack.
		maps.Copy(configuration.Files, s.stack.Files)
		return configuration, diags
	}
	return s.loadDirectory(engine)
}

// loadDirectory loads a configuration with the values of its variables: those of the options,
// or else those of the files that no option names, or else those of the environment.
func (s source) loadDirectory(engine config.Engine) (*config.Config, hcl.Diagnostics) {
	values, diags := config.AutomaticValues(s.dir)
	if diags.HasErrors() {
		return &config.Config{}, diags
	}
	for name := range s.inputs {
		delete(values, name)
	}
	if values == nil {
		values = map[string]config.Given{}
	}
	maps.Copy(values, s.values)
	if s.asksValues != nil {
		if missing := config.Missing(s.dir, s.inputs, values); len(missing) > 0 {
			given, err := s.asksValues(missing)
			if err != nil {
				return &config.Config{}, hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "No value", Detail: err.Error()}}
			}
			// The next time, they are known.
			maps.Copy(s.inputs, given)
		}
	}
	return config.LoadWith(s.dir, s.inputs, values, engine)
}

// hasValues tells whether the options give values to the variables.
func (s source) hasValues() bool { return len(s.inputs)+len(s.values) > 0 }

// parseSource parses the options of a command that works on the configuration of the
// working directory and takes no argument. The command ends with the exit code when ok is
// false.
func parseSource(flags *flagSet, args []string, stderr io.Writer) (from source, code int, ok bool) {
	return parseAfter(0, "", flags, args, stderr)
}

// parseAfter does the same for a command that takes some arguments. The text tells what is
// missing without them.
func parseAfter(count int, missing string, flags *flagSet, args []string, stderr io.Writer) (from source, code int, ok bool) {
	addSource(flags, &from)
	if shown := viewOf(stderr); commandNamed(commands(), flags.name).wants("input") {
		from.asksValues = func(missing []*config.Variable) (map[string]string, error) {
			return askValues(shown, missing, stderr)
		}
	}
	code, ok = parseArguments(flags, args, count, count, missing, stderr)
	return from, code, ok
}

// parseArguments parses the options of a command that takes between least and most
// arguments.
func parseArguments(flags *flagSet, args []string, least, most int, missing string, stderr io.Writer) (code int, ok bool) {
	switch code, ok = parse(flags, args, stderr); {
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
	*from = source{dir: ".", inputs: map[string]string{}, values: map[string]config.Given{}}
	one := commandNamed(commands(), flags.name)
	if one.wants("unit") {
		flags.StringVar(&from.unitName, "unit")
	}
	if !one.wants("var") {
		return
	}
	flags.Func("var", func(text string) error {
		name, value, ok := strings.Cut(text, "=")
		if !ok || name == "" {
			return errors.New("a variable is given as NAME=VALUE")
		}
		from.inputs[name] = value
		delete(from.values, name)
		return nil
	})
	flags.Func("var-file", func(path string) error {
		values, diags := config.ReadValues(path)
		if diags.HasErrors() {
			return diags
		}
		for name, value := range values {
			from.values[name] = value
			delete(from.inputs, name)
		}
		return nil
	})
}

// askValues asks for the values of variables, on a terminal. Nothing is asked otherwise: the
// configuration tells which one it needs.
func askValues(shown *view, missing []*config.Variable, stderr io.Writer) (map[string]string, error) {
	given := map[string]string{}
	if shown.terminal == nil || shown.asksNothing || shown.onlyEvents {
		return given, nil
	}
	for _, variable := range missing {
		text := paint(stderr, bold, variable.Address()) + "\n"
		if variable.Description != "" {
			text += "  " + harmless(variable.Description) + "\n"
		}
		_ = printTo(stderr, text+"  Value: ")
		read := func() (err error) {
			given[variable.Name], err = readLine(shown.terminal)
			return err
		}
		var err error
		if file, ok := shown.terminal.(*os.File); ok && variable.Sensitive {
			err = withoutEcho(file, read)
			_ = printTo(stderr, "\n")
		} else {
			err = read()
		}
		if err != nil {
			return nil, fmt.Errorf("no value was given to %s", variable.Address())
		}
	}
	return given, nil
}

// readLine reads a line and nothing after it, which is for the next question.
func readLine(input io.Reader) (string, error) {
	var line []byte
	for one := make([]byte, 1); ; {
		n, err := input.Read(one)
		switch {
		case n == 1 && one[0] == '\n':
			return strings.TrimSuffix(string(line), "\r"), nil
		case n == 1:
			line = append(line, one[0])
		case err != nil:
			return "", err
		}
	}
}

// wants tells whether a command does something with an option.
func (c *command) wants(name string) bool {
	return slices.ContainsFunc(c.options, func(one option) bool { return one.name == name })
}

// parseNamed parses the arguments of a command that takes a name. The text tells what is
// missing without it.
func parseNamed(flags *flagSet, args []string, missing string, stderr io.Writer) (name string, from source, code int, ok bool) {
	from = newSource(".")
	flags.StringVar(&from.unitName, "unit")
	code, ok = parseArguments(flags, args, 1, 1, missing, stderr)
	return flags.Arg(0), from, code, ok
}

// tellChanges keeps that there are changes to make, for the exit code.
func (s source) tellChanges() {
	if s.changing != nil {
		s.changing.Store(true)
	}
}

// addWaves adds the options that change the machines in waves.
func addWaves(flags *flagSet, options *plan.Options) {
	flags.IntVar(&options.Wave, "wave")
	flags.Func("max-failures", func(text string) (err error) {
		options.MaxFailures, err = plan.ParseLimit(text)
		return err
	})
}

// checkWaves tells what is wrong in the options of the waves, and is empty when nothing is.
func checkWaves(flags *flagSet, options plan.Options) string {
	switch {
	case options.Wave < 0:
		return "a wave has at least one machine"
	case flags.isGiven("max-failures") && options.Wave == 0:
		return "-max-failures counts the machines of a wave: it needs -wave"
	}
	return ""
}

func newSource(dir string) source { return source{dir: dir} }

// addSSHConfig adds the option of the commands that reach the hosts.
func addSSHConfig(flags *flagSet) *string { return flags.String("ssh-config") }

// addParallelism adds the option of the commands that make a plan. It stays 0 when
// it is not given.
func addParallelism(flags *flagSet) *int {
	number := new(int)
	flags.Func("parallelism", func(text string) (err error) {
		if *number, err = strconv.Atoi(text); err != nil || *number < 1 {
			return errors.New("the number of operations at the same time is 1 or more")
		}
		return nil
	})
	return number
}

// warnNewKey tells that the key of the states was created: losing it loses
// them.
func warnNewKey(stderr io.Writer, saved *state.Store, key string) {
	if saved.KeyCreated {
		newKey(stderr, key)
	}
}

func newKey(stderr io.Writer, key string) {
	_, _ = fmt.Fprintf(stderr, "The state is encrypted with a new key, %s.\n%s\n", key,
		paint(stderr, yellow, "Keep a copy of it: without it, the state cannot be read."))
}
