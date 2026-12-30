// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"errors"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// validate checks the configuration of a directory without reaching any
// host.
func validate(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("validate")
	asJSON := flags.Bool("json", false)
	tests := &testFiles{}
	flags.add([]string{"no-tests"}, func(text string) error { return setBool(&tests.none, text) }, true)
	addTestDirectory(flags, &tests.directory)
	var from source
	addSource(flags, &from)
	if code, ok := parseArguments(flags, args, 0, 1, "", stderr); !ok {
		return code
	}
	if flags.NArg() == 1 {
		from.dir = flags.Arg(0)
	}
	from.tests = tests
	return writeDocument(*asJSON, stdout, stderr, func(asJSON bool, stdout io.Writer) int {
		if asJSON {
			return validateAsJSON(from, stdout, stderr)
		}
		return validateAll(from, stdout, stderr, func(_ source, configuration *config.Config, diags hcl.Diagnostics) int {
			return report(stderr, configuration, diags)
		})
	})
}

// testFiles tells which files of tests are checked with a configuration.
type testFiles struct {
	none      bool
	directory string
}

// exist tells whether there are tests to check. Without the directory, there are none unless
// it was named.
func (f *testFiles) exist(dir string) bool {
	return f.directory != config.TestDirectory || isDirectory(filepath.Join(dir, f.directory))
}

// addTestDirectory adds the option that names the directory of the tests.
func addTestDirectory(flags *flagSet, directory *string) {
	*directory = config.TestDirectory
	flags.StringVar(directory, "test-directory")
}

// validateAll checks a configuration, or the units of a stack until one is wrong. It
// gives what it finds to tell, which returns the exit code.
func validateAll(from source, stdout, stderr io.Writer, tell func(source, *config.Config, hcl.Diagnostics) int) int {
	// The units give their outputs to the next ones, without any value.
	outputs := map[string]map[string]config.RemoteOutput{}
	return eachUnit(from, stdout, stderr, func(from source) int {
		if from.unit != nil {
			if err := from.give(outputs); err != nil {
				configuration, diags := mistakesOf(err)
				return tell(from, configuration, diags)
			}
		}
		configuration, diags := check(from)
		if code := tell(from, configuration, diags); code != ExitOK {
			return code
		}
		if from.unit != nil {
			outputs[from.unit.Name] = unknownOutputs(configuration)
		}
		return printTo(stdout, paint(stdout, green, "The configuration is valid.\n"))
	})
}

// unknownOutputs returns the outputs of a configuration without their values.
func unknownOutputs(configuration *config.Config) map[string]config.RemoteOutput {
	given := map[string]config.RemoteOutput{}
	for output, declared := range configuration.Outputs {
		given[output] = config.RemoteOutput{Value: cty.UnknownVal(declared.Value.Type()), Sensitive: declared.Sensitive}
	}
	return given
}

func check(from source) (*config.Config, hcl.Diagnostics) {
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	defer engine.Close()
	configuration, diags := from.load(engine)
	if !diags.HasErrors() {
		diags = append(diags, plan.Check(configuration)...)
	}
	if from.tests == nil || from.tests.none || !from.tests.exist(from.dir) {
		return configuration, diags
	}
	tests, testDiags := config.LoadTestsIn(from.dir, from.tests.directory)
	files := maps.Clone(configuration.Files)
	if files == nil {
		files = map[string]*hcl.File{}
	}
	maps.Copy(files, tests.Files)
	shown := *configuration
	shown.Files = files
	return &shown, append(diags, testDiags...)
}

// mistakesOf returns an error as diagnostics, with the files that they point to.
func mistakesOf(err error) (*config.Config, hcl.Diagnostics) {
	var mistake *configurationError
	if errors.As(err, &mistake) {
		return &config.Config{Files: mistake.files}, mistake.Diagnostics
	}
	return &config.Config{}, hcl.Diagnostics{{Severity: hcl.DiagError, Summary: err.Error()}}
}

// validity tells whether a configuration is valid. The names are those of terraform
// validate -json, except the header and the unit.
type validity struct {
	jsonHeader
	Valid       bool         `json:"valid"`
	Errors      int          `json:"error_count"`
	Warnings    int          `json:"warning_count"`
	Diagnostics []diagnostic `json:"diagnostics"`
}

type diagnostic struct {
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
	Detail   string `json:"detail"`
	// Range is where it is, nil when it is about no file.
	Range *fileRange `json:"range,omitempty"`
	// Unit is the unit of a stack that has it.
	Unit string `json:"unit,omitempty"`
}

type fileRange struct {
	Filename string   `json:"filename"`
	Start    position `json:"start"`
	End      position `json:"end"`
}

type position struct {
	Line   int `json:"line"`
	Column int `json:"column"`
	Byte   int `json:"byte"`
}

func validateAsJSON(from source, stdout, stderr io.Writer) int {
	found := validity{jsonHeader: newJSONHeader(), Diagnostics: []diagnostic{}}
	tell := func(from source, _ *config.Config, diags hcl.Diagnostics) int {
		found.add(from, diags)
		if diags.HasErrors() {
			return ExitError
		}
		return ExitOK
	}
	var code int
	if _, _, err := open(from); err != nil {
		configuration, diags := mistakesOf(err)
		code = tell(from, configuration, diags)
	} else {
		code = validateAll(from, io.Discard, stderr, tell)
	}
	found.Valid = found.Errors == 0
	if written := printJSON(stdout, stderr, found); written != ExitOK {
		return written
	}
	return code
}

// add adds diagnostics in the order of the files.
func (v *validity) add(from source, diags hcl.Diagnostics) {
	diags = slices.Clone(diags)
	slices.SortStableFunc(diags, func(a, b *hcl.Diagnostic) int {
		var first, second hcl.Range
		if a.Subject != nil {
			first = *a.Subject
		}
		if b.Subject != nil {
			second = *b.Subject
		}
		if order := strings.Compare(first.Filename, second.Filename); order != 0 {
			return order
		}
		return first.Start.Byte - second.Start.Byte
	})
	for _, one := range diags {
		shown := diagnosticOf(one)
		if one.Severity == hcl.DiagWarning {
			v.Warnings++
		} else {
			v.Errors++
		}
		if from.unit != nil {
			shown.Unit = from.unit.Name
		}
		v.Diagnostics = append(v.Diagnostics, shown)
	}
}

// diagnosticOf returns a diagnostic for other programs.
func diagnosticOf(one *hcl.Diagnostic) diagnostic {
	shown := diagnostic{Severity: "error", Summary: one.Summary, Detail: one.Detail}
	if one.Severity == hcl.DiagWarning {
		shown.Severity = "warning"
	}
	if one.Subject != nil {
		shown.Range = &fileRange{Filename: one.Subject.Filename, Start: position(one.Subject.Start), End: position(one.Subject.End)}
	}
	return shown
}
