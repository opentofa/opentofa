// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"errors"
	"os"
	"path/filepath"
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
