// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/version"
)

// described returns the JSON of a plan, as another program reads it.
func (l *lab) described(plan *Plan) description {
	l.Helper()
	now := time.Now()
	text, err := plan.describe(now)
	l.check(err)
	var read description
	decoder := json.NewDecoder(bytes.NewReader(text))
	decoder.DisallowUnknownFields()
	l.check(decoder.Decode(&read))
	if again, err := plan.describe(now); err != nil || !bytes.Equal(text, again) {
		l.Errorf("got %s then %s (%v), want the same text", text, again, err)
	}
	if read.Format != 1 || read.Version != version.Version || !read.MadeAt.Equal(now) {
		l.Errorf("got the format %d of tofa %q, made at %s", read.Format, read.Version, read.MadeAt)
	}
	return read
}

// one returns the only change of a description.
func (l *lab) one(plan *Plan) changeDescription {
	l.Helper()
	read := l.described(plan)
	if len(read.Changes) != 1 {
		l.Fatalf("got %+v, want one change", read.Changes)
	}
	return read.Changes[0]
}

func TestDescribeDrift(t *testing.T) {
	l := newLab(t)
	file := l.file("a", "a", "one\n", "mode = \"0600\"")
	first := l.one(l.want([]string{"file.a: create"}, file))
	if first.Kind != "resource" || first.Type != "file" || first.Before != nil || first.Applied != nil || first.After.SHA256 == "" {
		t.Errorf("got %+v", first)
	}
	l.apply(l.want([]string{"file.a: create"}, file))
	read := l.described(l.want(nil, file))
	if len(read.Changes) != 0 || len(read.Unchanged) != 1 || read.Unchanged[0].Address != "file.a" || read.Unchanged[0].Action != None || read.Unchanged[0].Applied != nil {
		t.Errorf("got %+v and %+v, want one unchanged file", read.Changes, read.Unchanged)
	}

	l.overwrite("two\n")
	l.check(os.Chmod(l.path("a"), 0o644))
	changed := l.one(l.want([]string{"file.a: update"}, file))
	if !changed.Drifted || changed.Applied == nil || string(changed.Applied.Values["mode"]) != `"0600"` || string(changed.Before.Values["mode"]) != `"0644"` {
		t.Fatalf("got %+v, want the drift", changed)
	}
	if changed.Applied.SHA256 != first.After.SHA256 || changed.Before.SHA256 == first.After.SHA256 {
		t.Errorf("got the sums %s then %s", changed.Applied.SHA256, changed.Before.SHA256)
	}

	l.check(os.Remove(l.path("a")))
	gone := l.one(l.want([]string{"file.a: create"}, file))
	if !gone.Drifted || gone.Before != nil || gone.Applied == nil {
		t.Errorf("got %+v, want what was deleted", gone)
	}
}

// What is ignored changes without being a drift: it is not told.
func TestDescribeIgnoredDrift(t *testing.T) {
	l := newLab(t)
	file := func(mode string) string {
		return l.file("a", "a", "one\n", "mode = \""+mode+"\"\n  lifecycle { ignore_changes = [content] }")
	}
	l.apply(l.want([]string{"file.a: create"}, file("0600")))
	l.check(os.WriteFile(l.path("a"), []byte("two\n"), 0o600))
	if got := l.one(l.want([]string{"file.a: update"}, file("0644"))); got.Drifted || got.Applied != nil {
		t.Errorf("got %+v, want no drift", got)
	}
}

func TestDescribeSensitiveDrift(t *testing.T) {
	l := newLab(t)
	secret := []string{
		"variable \"password\" {\n  default = \"hunter2\"\n  sensitive = true\n}\n",
		strings.Replace(l.file("a", "a", "X", ""), "\"X\"", "var.password", 1),
	}
	l.apply(l.want([]string{"file.a: create"}, secret...))
	l.check(os.WriteFile(l.path("a"), []byte("hunter3"), 0o600))
	l.check(os.Chmod(l.path("a"), 0o640))
	plan := l.want([]string{"file.a: update"}, secret...)
	got := l.one(plan)
	for _, one := range []*objectDescription{got.Applied, got.Before, got.After} {
		if one == nil || one.SHA256 != "" || !slices.Equal(one.Sensitive, []string{"content"}) {
			t.Errorf("got %+v, want a place without its content", one)
		}
	}
	text, err := plan.describe(time.Now())
	l.check(err)
	if strings.Contains(string(text), "hunter") {
		t.Errorf("got a secret in %s", text)
	}
}

func TestDescribeReplacement(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", "")))
	got := l.described(l.want([]string{"file.a: replace", "action.command.x: run"}, l.file("a", "b", "one\n", ""),
		"action \"command\" \"x\" {\n  host = host.me\n  command = \"true\"\n  triggered_by = [file.a]\n}\n"))
	file, action := got.Changes[0], got.Changes[1]
	if !slices.Equal(file.ReplacedFor, []string{"path"}) || file.Drifted || file.Applied != nil {
		t.Errorf("got %+v, want another path", file)
	}
	if action.Kind != "action" || action.Type != "command" || !slices.Equal(action.TriggeredBy, []string{"file.a"}) || !slices.Equal(action.DependsOn, []string{"file.a"}) {
		t.Errorf("got %+v, want an action", action)
	}
	removed := l.one(l.want([]string{"file.a: delete"}))
	if removed.Kind != "resource" || removed.Type != "file" || removed.After != nil {
		t.Errorf("got %+v, want a removal", removed)
	}
}

func TestDescribeObjects(t *testing.T) {
	o := newObjects(t)
	thing := func(name, label string) string {
		return "resource \"test_thing\" \"a\" {\n  name = \"" + name + "\"\n  rule { port = 80 }\n  rule {\n    port = 81\n    label = \"" + label + "\"\n  }\n}\n"
	}
	plan := o.expect([]string{"test_thing.a: create"}, thing("a", "x"))
	made := o.one(plan)
	if made.Kind != "object" || made.Type != "test_thing" || made.Provider != "test" {
		t.Errorf("got %+v", made)
	}
	if !slices.Contains(made.After.Unknown, "rule") || !slices.Contains(made.After.UnknownParts, "rule[0].label") || slices.Contains(made.After.UnknownParts, "rule[1].label") {
		t.Errorf("got the unknown %q and %q", made.After.Unknown, made.After.UnknownParts)
	}
	if got, want := string(made.After.Partial["rule"]), `[{"label":null,"port":80},{"label":"x","port":81}]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if !slices.Contains(made.After.Sensitive, "secret") || slices.Contains(made.After.Unknown, "secret") {
		t.Errorf("got %+v, want a sensitive attribute", made.After)
	}
	o.apply(plan)
	o.outside("a", `"port":81`, `"port":82`)
	replaced := o.one(o.expect([]string{"test_thing.a: replace"}, thing("b", "x")))
	if !slices.Equal(replaced.ReplacedFor, []string{"name"}) || !replaced.Drifted || replaced.Applied == nil {
		t.Errorf("got %+v, want a replacement and a drift", replaced)
	}
}

func TestDescribeInputsAndOutputs(t *testing.T) {
	l := newLab(t)
	blocks := func(outputs string) string {
		return "variable \"a\" { default = [1] }\nvariable \"b\" {}\nvariable \"c\" {\n  default = \"hunter2\"\n  sensitive = true\n}\nvariable \"d\" { default = null }\n" + outputs
	}
	planned := func(outputs string) *Plan {
		plan, diags := l.plan(blocks(outputs))
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		return plan
	}
	l.apply(planned("output \"x\" { value = 1 }\noutput \"y\" { value = 1 }\n"))
	got := l.described(planned("output \"x\" { value = 2 }\noutput \"z\" {\n  value = var.c\n  sensitive = true\n}\n"))
	want := map[string]Action{"x": Update, "y": Delete, "z": Create}
	if len(got.Outputs) != len(want) {
		t.Errorf("got the outputs %+v", got.Outputs)
	}
	for name, action := range want {
		if got.Outputs[name].Action != action {
			t.Errorf("output %s: got %q, want %q", name, got.Outputs[name].Action, action)
		}
	}
	for name, value := range map[string]string{"a": "[1]", "b": "", "c": "", "d": "null"} {
		if one, ok := got.Variables[name]; !ok || string(one.Value) != value || one.Sensitive != (name == "c") {
			t.Errorf("variable %s: got %+v, want %q", name, one, value)
		}
	}
	if len(got.Configuration.Variables) != 4 || len(got.Configuration.Hosts) != 1 {
		t.Errorf("got the configuration %+v", got.Configuration)
	}
}

func TestKnownParts(t *testing.T) {
	value := cty.ObjectVal(map[string]cty.Value{
		"map":  cty.MapVal(map[string]cty.Value{"a.b": cty.UnknownVal(cty.String), "c": cty.StringVal("d")}),
		"null": cty.NullVal(cty.String),
		"set":  cty.SetVal([]cty.Value{cty.UnknownVal(cty.Number)}),
	})
	var unknown []string
	text, err := knownParts(value, cty.GetAttrPath("one"), &unknown)
	slices.Sort(unknown)
	if want := `{"map":{"a.b":null,"c":"d"},"null":null,"set":[null]}`; err != nil || string(text) != want {
		t.Errorf("got %s and %v, want %s", text, err, want)
	}
	if want := []string{`one.map["a.b"]`, "one.set[0]"}; !slices.Equal(unknown, want) {
		t.Errorf("got %q, want %q", unknown, want)
	}
}
