// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclwrite"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/state"
)

// hiddenOutput is shown in place of the value of a sensitive output.
const hiddenOutput = "(sensitive value)"

// outputs returns the outputs of a configuration as the state keeps them, and
// the names of those that are known after the changes. What is set aside stays as it was.
func outputs(configuration *config.Config, recorded *state.State) (map[string]*state.Output, map[string]bool, hcl.Diagnostics) {
	waiting := map[string]bool{}
	var diags hcl.Diagnostics
	list := map[string]*state.Output{}
	for _, name := range slices.Sorted(maps.Keys(configuration.Outputs)) {
		declared := configuration.Outputs[name]
		if engineOf(configuration).leavesOutput(declared) {
			if former := recorded.Outputs[name]; former != nil {
				list[name] = former
			}
			continue
		}
		if !declared.Value.IsWhollyKnown() && later(configuration) {
			waiting[name] = true
			continue
		}
		if !declared.Value.IsWhollyKnown() {
			diags = append(diags, unknownValue(configuration, declared.Address(), declared.Range))
			continue
		}
		value, err := ctyjson.Marshal(declared.Value, declared.Value.Type())
		if err == nil {
			var ty []byte
			ty, err = ctyjson.MarshalType(declared.Value.Type())
			list[name] = &state.Output{Value: value, Type: ty, Sensitive: declared.Sensitive}
		}
		if err != nil {
			diags = append(diags, failure("Cannot keep "+declared.Address(), err, declared.Range.Ptr()))
		}
	}
	return list, waiting, diags
}

// changedOutputs returns the names of the outputs that the plan changes.
func (p *Plan) changedOutputs() []string {
	if p.outputs == nil {
		return nil
	}
	names := maps.Clone(p.state.Outputs)
	if names == nil {
		names = map[string]*state.Output{}
	}
	maps.Copy(names, p.outputs)
	for name := range p.later {
		names[name] = nil
	}
	return slices.DeleteFunc(slices.Sorted(maps.Keys(names)), func(name string) bool {
		before, after := p.state.Outputs[name], p.outputs[name]
		return before != nil && after != nil && before.Sensitive == after.Sensitive &&
			bytes.Equal(before.Value, after.Value) && bytes.Equal(before.Type, after.Type)
	})
}

// ChangedOutputs returns the names of the outputs that the plan changes, or may change:
// some are only known once it is applied.
func (p *Plan) ChangedOutputs() []string { return p.changedOutputs() }

// showOutputs shows the outputs that change.
func (p *Plan) showOutputs(text *strings.Builder, reveals bool) error {
	names := p.changedOutputs()
	if len(names) == 0 {
		return nil
	}
	text.WriteString("Outputs:\n")
	for _, name := range names {
		before, after := p.state.Outputs[name], p.outputs[name]
		// A value that was sensitive, or becomes so, is not shown either.
		hide := !reveals && (before != nil && before.Sensitive || after != nil && after.Sensitive)
		var shown [2]string
		for i, output := range []*state.Output{before, after} {
			var err error
			switch {
			case i == 1 && p.later[name]:
				shown[i] = laterValue
			case output == nil:
				shown[i] = "(none)"
			case hide:
				shown[i] = hiddenOutput
			default:
				if shown[i], err = FormatOutput(output); err != nil {
					return fmt.Errorf("output.%s: %w", name, err)
				}
			}
		}
		if before == nil {
			fmt.Fprintf(text, "  %s: %s\n", name, shown[1])
		} else {
			fmt.Fprintf(text, "  %s: %s -> %s\n", name, shown[0], shown[1])
		}
	}
	text.WriteString("\n")
	return nil
}

// FormatOutput writes the value of an output as in HCL, sensitive or not.
func FormatOutput(output *state.Output) (string, error) {
	ty, err := ctyjson.UnmarshalType(output.Type)
	if err != nil {
		return "", err
	}
	value, err := ctyjson.Unmarshal(output.Value, ty)
	if err != nil {
		return "", err
	}
	return string(hclwrite.Format(hclwrite.TokensForValue(value).Bytes())), nil
}

// ShowOutputs writes the outputs, one after the other. The values of the sensitive ones are
// only there when it reveals them.
func ShowOutputs(w io.Writer, list map[string]*state.Output, reveals bool) error {
	for _, name := range slices.Sorted(maps.Keys(list)) {
		text := hiddenOutput
		if !list[name].Sensitive || reveals {
			var err error
			if text, err = FormatOutput(list[name]); err != nil {
				return fmt.Errorf("output.%s: %w", name, err)
			}
		}
		if _, err := fmt.Fprintf(w, "%s = %s\n", name, text); err != nil {
			return err
		}
	}
	return nil
}

// Outputs returns the outputs of the state: those of the plan once it is
// applied.
func (p *Plan) Outputs() map[string]*state.Output { return p.state.Outputs }

// RawOutput returns an output as a program wants it: a text, a number or a boolean, as it is.
func RawOutput(output *state.Output) (string, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(output.Value))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	switch value := value.(type) {
	case string:
		return value, nil
	case json.Number:
		return value.String(), nil
	case bool:
		return strconv.FormatBool(value), nil
	case nil:
		return "", errors.New("it is null: -raw only writes a text, a number or a boolean")
	}
	return "", errors.New("it has several values: -raw only writes a text, a number or a boolean. Use -json")
}
