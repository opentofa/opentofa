// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/opentofa/opentofa/internal/state"
)

// ShowManaged returns what a state has at an address, for a person. What must not be shown is
// only there when it reveals it. The address is one that the state manages.
func ShowManaged(saved *state.State, address string, reveals bool) (string, error) {
	var text strings.Builder
	if one := saved.Resources[address]; one != nil {
		fmt.Fprintf(&text, "# %s on %s\n", printable(address), one.Host)
		showStrings(&text, one.Attributes, one.Options)
		if sum := digest(one); one.Sensitive && !reveals {
			text.WriteString("content = " + hiddenOutput + "\n")
		} else if sum != "" {
			text.WriteString("content_sha256 = " + inHCL(cty.StringVal(sum)) + "\n")
		}
		for _, tag := range []struct {
			name string
			set  bool
		}{{"privileged", one.Privileged}, {"adopted", one.Adopted}, {"tainted", one.Tainted}} {
			if tag.set {
				text.WriteString(tag.name + " = true\n")
			}
		}
		showDependencies(&text, one.DependsOn)
		return format(text.String()), nil
	}
	one := saved.Objects[address]
	fmt.Fprintf(&text, "# %s of the provider %s\n", printable(address), one.Provider)
	ty, err := ctyjson.ImpliedType(one.Value)
	if err != nil {
		return "", fmt.Errorf("%s: %w", address, err)
	}
	value, err := ctyjson.Unmarshal(one.Value, ty)
	if err != nil || !ty.IsObjectType() {
		return "", fmt.Errorf("%s: its value is not an object", address)
	}
	for elements := value.ElementIterator(); elements.Next(); {
		name, attribute := elements.Element()
		switch {
		case attribute.IsNull():
		case !reveals && slices.Contains(one.Sensitive, name.AsString()):
			text.WriteString(name.AsString() + " = " + hiddenOutput + "\n")
		default:
			text.WriteString(name.AsString() + " = " + inHCL(attribute) + "\n")
		}
	}
	if one.Unfinished {
		text.WriteString("unfinished = true\n")
	}
	if one.Tainted {
		text.WriteString("tainted = true\n")
	}
	showDependencies(&text, one.DependsOn)
	return format(text.String()), nil
}

func showStrings(text *strings.Builder, lists ...map[string]string) {
	all := map[string]cty.Value{}
	for _, list := range lists {
		for name, value := range list {
			all[name] = cty.StringVal(value)
		}
	}
	for elements := cty.ObjectVal(all).ElementIterator(); elements.Next(); {
		name, value := elements.Element()
		text.WriteString(name.AsString() + " = " + inHCL(value) + "\n")
	}
}

func showDependencies(text *strings.Builder, list []string) {
	if len(list) == 0 {
		return
	}
	text.WriteString("depends_on = [\n")
	for _, address := range list {
		text.WriteString(printable(address) + ",\n")
	}
	text.WriteString("]\n")
}

func inHCL(value cty.Value) string { return string(hclwrite.TokensForValue(value).Bytes()) }

func format(text string) string { return string(hclwrite.Format([]byte(text))) }
