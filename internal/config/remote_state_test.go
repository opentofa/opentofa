// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

// remote is an engine that only gives the outputs of other configurations.
type remote struct {
	Engine
	outputs map[string]RemoteOutput
	err     error
	asked   []*RemoteState
}

func (r *remote) RemoteOutputs(source *RemoteState) (map[string]RemoteOutput, bool, error) {
	r.asked = append(r.asked, source)
	return r.outputs, true, r.err
}

func loadRemote(t *testing.T, engine Engine, text string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	configuration, diags := Load(dir, nil, engine)
	if diags.HasErrors() {
		return configuration, diags
	}
	return configuration, nil
}

func wantText(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Errorf("got %v, want %q in it", err, text)
	}
}

const network = "remote_state \"network\" { source = \"../network\" }\n"

func TestRemoteState(t *testing.T) {
	engine := &remote{outputs: map[string]RemoteOutput{
		"address": {Value: cty.StringVal("10.0.0.1")},
		"token":   {Value: cty.StringVal("hunter2"), Sensitive: true},
	}}
	configuration, err := loadRemote(t, engine, network+
		"host \"web\" { address = remote_state.network.address }\n"+
		"output \"token\" {\n  value = remote_state.network.token\n  sensitive = true\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := configuration.Hosts["web"].Value.GetAttr("address"); got.AsString() != "10.0.0.1" {
		t.Errorf("got %v, want the output of the other configuration", got)
	}
	if len(engine.asked) != 1 || engine.asked[0].Directory != filepath.Join(filepath.Dir(configuration.dir), "network") {
		t.Errorf("got %v, want the other directory", engine.asked)
	}

	_, err = loadRemote(t, engine, network+"output \"token\" { value = remote_state.network.token }\n")
	wantText(t, err, "uses a sensitive value")
	_, err = loadRemote(t, engine, network+"output \"a\" { value = remote_state.network.none }\n")
	wantText(t, err, "none")
	_, err = loadRemote(t, &remote{err: errors.New("no route")}, network)
	wantText(t, err, "Cannot read remote_state.network; no route.")
}

func TestRemoteStateIsUnknownWithoutReader(t *testing.T) {
	configuration, err := loadRemote(t, nil, network+
		"output \"a\" { value = remote_state.network.a }\nresource \"file\" \"a\" {\n  host = host.web\n  path = remote_state.network.path\n}\nhost \"web\" { address = remote_state.network.address }\n")
	if err != nil {
		t.Fatal(err)
	}
	if value := configuration.Outputs["a"].Value; value.IsKnown() {
		t.Errorf("got %v, want an unknown value", value)
	}
}

func TestRemoteStateErrors(t *testing.T) {
	const bucket = "  state \"s3\" {\n    bucket = \"states\"\n    path = \"network\"\n    region = \"r\"\n  }\n"
	tests := []struct{ name, text, want string }{
		{"nothing", "remote_state \"a\" {}\n", "either a source"},
		{"both", "remote_state \"a\" {\n  source = \"../a\"\n" + bucket + "}\n", "either a source"},
		{"source and unit", "remote_state \"a\" {\n  source = \"../a\"\n  unit = \"a\"\n}\n", "either a source"},
		{"unit and state", "remote_state \"a\" {\n  unit = \"a\"\n" + bucket + "}\n", "either a source"},
		{"name of a unit", "remote_state \"a\" { unit = \"../a\" }\n", "the name of another unit"},
		{"reference to a unit", "remote_state \"a\" { unit = unit.a }\n", "Variables not allowed"},
		{"not a path", "remote_state \"a\" { source = \"network\" }\n", "starts with ./ or ../"},
		{"variable", "variable \"v\" {}\nremote_state \"a\" { source = var.v }\n", "Variables not allowed"},
		{"twice", network + network, "remote_state.network is already declared"},
		{"undeclared", "output \"a\" { value = remote_state.none.a }\n", "remote_state.none is not declared"},
		{"this computer", "remote_state \"a\" {\n  state \"local\" { encrypted = false }\n}\n", "given by its source"},
		{"bad bucket", "remote_state \"a\" {\n  state \"consul\" {}\n}\n", "The kinds are"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadRemote(t, nil, tt.text)
			wantText(t, err, tt.want)
		})
	}
	if _, err := loadRemote(t, nil, "remote_state \"a\" {\n"+bucket+"}\n"); err != nil {
		t.Error(err)
	}
}

// readsUnit writes, next to a stack, a configuration that reads the unit a.
func readsUnit(t *testing.T, stack, text string) (dir string) {
	t.Helper()
	dir = stackOf(t, stack)
	reads := filepath.Join(filepath.Dir(dir), "reads")
	if err := os.Mkdir(reads, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reads, "main.hcl"), []byte("remote_state \"other\" { unit = \"a\" }\n"+text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRemoteStateOfAUnit(t *testing.T) {
	dir := readsUnit(t, "unit \"b\" { source = \"../reads\" }\nunit \"c\" {\n  source = \"../unit\"\n  depends_on = [unit.b]\n}\nunit \"a\" { source = \"../unit\" }\n",
		"output \"id\" { value = remote_state.other.id }\noutput \"token\" {\n  value = remote_state.other.token\n  sensitive = true\n}\n")
	stack, diags := ReadStack(dir)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if want := []string{"a", "b", "c"}; !slices.Equal(stack.Order, want) {
		t.Errorf("got the order %v, want %v", stack.Order, want)
	}
	outputs := map[string]map[string]RemoteOutput{"a": {"id": {Value: cty.StringVal("42")}, "token": {Value: cty.StringVal("hunter2"), Sensitive: true}}}
	// Another engine has nothing to read.
	loaded, diags := stack.Load(stack.Units["b"], nil, outputs, &remote{err: errors.New("no route")})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	made, err := loaded.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	text, err := json.Marshal(made)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := &Snapshot{}
	if err := json.Unmarshal(text, snapshot); err != nil {
		t.Fatal(err)
	}
	saved, diags := snapshot.Load(nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	for _, configuration := range []*Config{loaded, saved} {
		if got := configuration.Outputs["id"].Value; !got.RawEquals(cty.StringVal("42")) {
			t.Errorf("got %#v, want the output of the unit", got)
		}
	}

	// Its sensitive outputs stay so, in the plan too.
	overwrite := func(text string) {
		if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "reads", "main.hcl"), []byte("remote_state \"other\" { unit = \"a\" }\n"+text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	overwrite("output \"token\" { value = remote_state.other.token }\n")
	_, diags = stack.Load(stack.Units["b"], nil, outputs, nil)
	wantText(t, diags, "uses a sensitive value")
	snapshot.Files[filepath.Join(filepath.Dir(dir), "reads", "main.hcl")] = []byte("remote_state \"other\" { unit = \"a\" }\noutput \"token\" { value = remote_state.other.token }\n")
	_, diags = snapshot.Load(nil)
	wantText(t, diags, "uses a sensitive value")
	overwrite("output \"none\" { value = remote_state.other.none }\n")
	_, diags = stack.Load(stack.Units["b"], nil, outputs, nil)
	wantText(t, diags, "none")

	// On its own, it is checked without the values.
	overwrite("output \"id\" { value = remote_state.other.id }\n")
	if alone, diags := Load(filepath.Join(filepath.Dir(dir), "reads"), nil, nil); diags.HasErrors() || alone.Outputs["id"].Value.IsKnown() {
		t.Errorf("got %v, want an unknown value", diags)
	}
}

func TestRemoteStateOfAUnitMistakes(t *testing.T) {
	const b = "unit \"b\" { source = \"../reads\" }\n"
	for text, want := range map[string]string{
		b:                                        "unit.a, which remote_state.other reads in",
		"unit \"a\" { source = \"../reads\" }\n": "a -> a",
		b + "unit \"a\" {\n  source = \"../unit\"\n  depends_on = [unit.b]\n}\n": "a -> b -> a",
	} {
		_, diags := ReadStack(readsUnit(t, text, ""))
		wantText(t, diags, want)
	}
	dir := readsUnit(t, b+"unit \"a\" { source = \"../unit\" }\n", "")
	caller := filepath.Join(filepath.Dir(dir), "unit")
	if err := os.WriteFile(filepath.Join(caller, "main.hcl"), []byte("module \"m\" { source = \"../reads\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, diags := Load(caller, nil, nil)
	wantText(t, diags, "Unit read in a module")
}
