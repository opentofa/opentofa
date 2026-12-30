// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"testing"
)

//go:embed testdata/tofu-1.13.13
var reference string

// refusedOfTofu are the options of tofu that tofa refuses. Its table tells the reason of each one,
// which the user reads.
var refusedOfTofu = []string{
	"apply -lint", "console -json", "console -json-into", "destroy -destroy", "destroy -refresh-only",
	"import -config", "init -backend-config", "init -lock", "init -plugin-dir", "plan -generate-config-out",
	"plan -lint", "providers lock -fs-mirror", "providers lock -net-mirror", "providers lock -oci-mirror",
	"refresh -lint", "validate -lint",
}

// otherArguments are the commands that do not take as many arguments as those of tofu.
var otherArguments = map[string]string{
	"destroy":  "tofu refuses the plan that its help shows, as tofa does",
	"show":     "a single thing is shown",
	"state rm": "tofu refuses it without an address, although its help does not tell",
}

// TestGlobalReference compares the global options: only -no-color is not one of tofu.
func TestGlobalReference(t *testing.T) {
	var names []string
	for _, one := range globalOptions() {
		names = append(names, one.name)
	}
	if want := []string{"chdir", "help", "version", "no-color", "install-autocomplete", "uninstall-autocomplete"}; !slices.Equal(names, want) {
		t.Errorf("got the global options %q, want %q", names, want)
	}
}

// TestReference compares the commands, their arguments and their options with those of tofu.
func TestReference(t *testing.T) {
	left := map[string]*command{}
	for _, one := range allCommands() {
		left[one.name] = one
	}
	var refused []string
	for line := range strings.Lines(reference) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "|")
		name, arguments := strings.TrimSpace(fields[0]), strings.TrimSpace(fields[1])
		one := left[name]
		if one == nil {
			t.Errorf("tofa has no command %s", name)
			continue
		}
		delete(left, name)
		if one.isOwn() {
			t.Errorf("%s is shown as a command that tofu does not have", name)
		}
		if same := one.countArguments() == arguments; same == (otherArguments[name] != "") {
			t.Errorf("%s takes %s arguments, and with tofu %s: the exceptions tell %q", name, one.countArguments(), arguments, otherArguments[name])
		}
		isGroup := len(one.subcommands) > 0
		own, others := one.ownOptions()
		for text := range strings.FieldsSeq(fields[2]) {
			option, isValued := strings.CutSuffix(strings.TrimPrefix(text, "-"), "=")
			if at := indexOf(one.refused, option); at >= 0 {
				refused = append(refused, name+" -"+option)
				if one.refused[at].text == "" || one.refused[at].isBool() == isValued {
					t.Errorf("%s refuses -%s without a reason, or not as an option of its kind", name, option)
				}
				continue
			}
			at := indexOf(others, option)
			if at < 0 {
				t.Errorf("%s has no -%s", name, option)
				continue
			}
			if others[at].isBool() == isValued {
				t.Errorf("%s has -%s, but of another kind: %s", name, option, others[at])
			}
			others = slices.Delete(others, at, at+1)
		}
		for _, one := range others {
			// The common ones are also those of the commands that only have subcommands.
			if one.name != "help" && !isGroup {
				t.Errorf("%s has -%s, which tofu does not have, and its help does not tell so", name, one.name)
			}
		}
		for _, one := range own {
			if strings.Contains(fields[2], "-"+one.name+" ") || strings.Contains(fields[2], "-"+one.name+"=") {
				t.Errorf("%s has -%s, which its help tells that tofu does not have", name, one.name)
			}
		}
	}
	for name, one := range left {
		if !one.isOwn() {
			t.Errorf("tofu has no command %s, and the help does not tell so", name)
		}
	}
	slices.Sort(refused)
	if !slices.Equal(refused, refusedOfTofu) {
		t.Errorf("got the refused options %q, want %q", refused, refusedOfTofu)
	}
}

func indexOf(list []option, name string) int {
	return slices.IndexFunc(list, func(one option) bool { return one.name == name })
}

// countArguments returns the least and the most arguments of a command, as the reference does.
func (c *command) countArguments() string {
	least, most := 0, 0
	for _, word := range strings.Fields(c.arguments) {
		switch {
		case word == "[options]":
			continue
		case strings.Contains(word, "..."):
			most = -1
		default:
			most++
		}
		if word[0] != '[' {
			least++
		}
	}
	if most < 0 {
		return fmt.Sprintf("%d *", least)
	}
	return fmt.Sprintf("%d %d", least, most)
}
