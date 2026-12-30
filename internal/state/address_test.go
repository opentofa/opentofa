// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestParseAddress(t *testing.T) {
	for text, ok := range map[string]bool{
		"file.motd": true, "file.motd[0]": true, `file.motd["a.b"]`: true, `file.motd["a\"]."]`: true,
		"module.web": true, `module.web["a"].file.motd`: true, "module.a.module.b[0]": true,
		"action.command.look": true, "module.web.action.command.look": true,
		"": false, "file": false, "file.": false, ".a": false, "file[0].motd": false, "file.motd[0]x": false,
		`file.motd["a]`: false, "file.motd[0": false, "module.web.file": false, "file.a.b": false, "file.a (former object)": false,
		"../a.b": false,
	} {
		if parsed, err := ParseAddress(text); (err == nil) != ok || ok && parsed.String() != text {
			t.Errorf("%s: got %q and %v, want an address: %t", text, parsed, err, ok)
		}
	}
}

// several returns a state with instances, modules, an object and what refers to them.
func several() *State {
	resource := func(host string, dependsOn ...string) *Resource {
		return &Resource{Type: "file", Host: host, Attributes: map[string]string{"path": "/a"}, DependsOn: dependsOn}
	}
	return &State{
		Format: format, Serial: 3,
		Resources: map[string]*Resource{
			"file.a":                 resource("one"),
			`file.many["a.b"]`:       resource("one", "file.a"),
			`file.many["c"]`:         resource("two"),
			"file.manya":             resource("two", `file.many["a.b"]`, `file.many["c"]`),
			`module.web["x"].file.a`: resource("two", "file.a", `module.web["x"].file.b`),
			`module.web["x"].file.b`: resource("two"),
			"module.webby.file.a":    resource("two"),
			"file.a (former object)": resource("one", "file.a"),
		},
		Objects: map[string]*Object{"test_thing.a": {Provider: "test", Type: "test_thing", Value: json.RawMessage(`{}`), DependsOn: []string{"file.a"}}},
		Pending: map[string]bool{`module.web["x"].action.command.look`: true},
		Actions: map[string]*Action{"action.command.after": {Triggers: []string{"file.a"}}},
		Undo:    map[string][]Undo{`module.web["x"].action.command.look`: {{Machine: "two"}}},
	}
}

func TestNamed(t *testing.T) {
	for name, want := range map[string]string{
		"file.a":                       "file.a",
		"file.many":                    `file.many["a.b"] file.many["c"]`,
		`file.many["c"]`:               `file.many["c"]`,
		"module.web":                   `module.web["x"].file.a module.web["x"].file.b`,
		`module.web["x"].file.b`:       `module.web["x"].file.b`,
		"module.webby":                 "module.webby.file.a",
		"host.one":                     `file.a|file.a (former object)|file.many["a.b"]`,
		"file":                         "",
		"file.b":                       "",
		"module.web.file.a":            "",
		"host.three":                   "",
		"file.a (former object)":       "file.a (former object)",
		`module.web["x"].file.a.other`: "",
	} {
		separator := " "
		if strings.Contains(want, "|") || strings.Contains(want, "(") {
			separator = "|"
		}
		if got := strings.Join(several().Named(name), separator); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestMove(t *testing.T) {
	for _, tt := range []struct{ from, to, want string }{
		{"file.a", "file.z", "file.a>file.z file.a (former object)>file.z (former object)"},
		{"file.a", "file.z[0]", "file.a>file.z[0] file.a (former object)>file.z[0] (former object)"},
		{"file.a", `module.new.file.a`, "file.a>module.new.file.a file.a (former object)>module.new.file.a (former object)"},
		{"file.many", "file.z", `file.many["a.b"]>file.z["a.b"] file.many["c"]>file.z["c"]`},
		{`file.many["c"]`, "file.z", `file.many["c"]>file.z`},
		{"module.web", "module.site", `module.web["x"].action.command.look>module.site["x"].action.command.look module.web["x"].file.a>module.site["x"].file.a module.web["x"].file.b>module.site["x"].file.b`},
		{`module.web["x"]`, "module.site", `module.web["x"].action.command.look>module.site.action.command.look module.web["x"].file.a>module.site.file.a module.web["x"].file.b>module.site.file.b`},
		{"action.command.after", "action.command.then", "action.command.after>action.command.then"},
	} {
		saved := several()
		count := len(saved.Addresses())
		moves, err := saved.Move(tt.from, tt.to)
		var texts []string
		for _, one := range moves {
			texts = append(texts, one.From+">"+one.To)
		}
		if got := strings.Join(texts, " "); err != nil || got != tt.want {
			t.Errorf("%s to %s: got %q and %v, want %q", tt.from, tt.to, got, err, tt.want)
		}
		text, err := json.Marshal(saved)
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range moves {
			quoted, _ := json.Marshal(one.From)
			if strings.Contains(string(text), string(quoted)) {
				t.Errorf("%s is still in %s", one.From, text)
			}
		}
		if len(saved.Addresses()) != count {
			t.Errorf("%s to %s: got %q, want %d addresses", tt.from, tt.to, saved.Addresses(), count)
		}
	}
	saved := several()
	if _, err := saved.Move(`module.web["x"].file.b`, "file.b"); err != nil || !slices.Equal(saved.Resources[`module.web["x"].file.a`].DependsOn, []string{"file.a", "file.b"}) {
		t.Errorf("got %v and %q, want the new address in what depends on it", err, saved.Resources[`module.web["x"].file.a`].DependsOn)
	}
}

func TestMoveIsRefused(t *testing.T) {
	before, _ := json.Marshal(several())
	for _, tt := range [][3]string{
		{"file.none", "file.z", "nothing in the state is file.none"},
		{"file.a", "file.manya", "file.manya is already in the state"},
		{"file.a", "file.many", `file.many["a.b"] is already in the state`},
		{`file.many["c"]`, "file.many", `file.many["a.b"] is already in the state`},
		{"file.a", "file.a", "file.a is already in the state"},
		{"file.many", "file.z[0]", "file.many has several instances"},
		{"file.a", "package.a", "a file cannot become a package"},
		{"file.a", "module.a", "not of the same kind"},
		{"module.web", "module.webby[0]", "module.web has several instances"},
		{`module.web["x"]`, "module.webby", "module.webby.file.a is already in the state"},
		{"file", "file.b", "not the address"},
		{"file.a", "b", "not the address"},
	} {
		saved := several()
		if _, err := saved.Move(tt[0], tt[1]); err == nil || !strings.Contains(err.Error(), tt[2]) {
			t.Errorf("%s to %s: got %v, want %q", tt[0], tt[1], err, tt[2])
		}
		if after, _ := json.Marshal(saved); string(after) != string(before) {
			t.Errorf("%s to %s: the state changed", tt[0], tt[1])
		}
	}
}
