// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNeedsOfModules(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"main.hcl":   "providers {\n  b = { source = \"./terraform-provider-b\" }\n  a = { source = \"org/a\", version = \"~> 1.0\" }\n}\nmodule \"one\" { source = \"./m\" }\nmodule \"two\" { source = \"./m\" }\n",
		"m/main.hcl": "providers {\n  other = { source = \"org/a\" }\n}\nmodule \"in\" { source = \"../n\" }\n",
		"n/main.hcl": "providers {\n  c = { source = \"org/c\" }\n}\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Without a way to open the remote modules, the installed ones are used.
	required, diags := ReadRequirements(dir, nil, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	root := required.Root
	if len(root.Sources) != 2 || root.Sources[0].Name != "a" || root.Sources[1].Published != nil {
		t.Errorf("got %+v, want both providers of the configuration", root.Sources)
	}
	one, two := root.Calls["one"], root.Calls["two"]
	if one == nil || one != two || len(one.Sources) != 1 || one.Sources[0].Name != "other" || one.Calls["in"].Sources[0].Name != "c" {
		t.Errorf("got %+v and %+v, want what the module needs, twice", one, two)
	}
	var names []string
	for _, source := range required.Sources() {
		names = append(names, source.Name)
	}
	if len(names) != 3 || names[0] != "a" || names[1] != "b" || names[2] != "c" {
		t.Errorf("got %q, want each provider once", names)
	}
}
