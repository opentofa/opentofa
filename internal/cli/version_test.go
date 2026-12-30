// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"path/filepath"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/version"
)

func TestVersion(t *testing.T) {
	dir := t.TempDir()
	platform := registry.ThisPlatform.String()
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "version")
	if want := "tofa " + version.Version + "\non " + platform + "\n"; stdout != want {
		t.Errorf("got %q, want %q", stdout, want)
	}
	overwrite(t, filepath.Join(dir, registry.LockFile), "provider \"registry.opentofu.org/hashicorp/random\" {\n  version = \"3.7.2\"\n  hashes  = []\n}\n")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "version")
	wantContains(t, stdout, "\n+ provider registry.opentofu.org/hashicorp/random 3.7.2\n")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "version", "-json")
	got := decoded[struct {
		Format    int
		Version   string `json:"tofa_version"`
		Platform  string
		Providers map[string]string
	}](t, stdout)
	if got.Format != 1 || got.Version != version.Version || got.Platform != platform || got.Providers["registry.opentofu.org/hashicorp/random"] != "3.7.2" {
		t.Errorf("got %+v", got)
	}

	overwrite(t, filepath.Join(dir, registry.LockFile), "provider {\n")
	run(t, ExitError, "", "-chdir="+dir, "version")
	run(t, ExitError, "", "version", dir, "other")
}
