// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/resource"
)

func TestSurvey(t *testing.T) {
	dir := t.TempDir()
	// A machine that has one package, whose unit is nowhere.
	script := `#!/bin/sh
for name; do :; done
case "$*" in
*db-fsys*) printf 'tool\n /usr/lib/systemd/system/none-of-tofa.service\n' ;;
*Depends*|*Conffiles*) ;;
*) case $name in dpkg|tool) echo "installed 1.0" ;; *) exit 1 ;; esac ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "dpkg-query"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	client := connect(t, &Server{Root: "/"})

	object, err := client.Do(Request{Operation: Survey, Type: "package", Key: "tool"})
	if err != nil {
		t.Fatal(err)
	}
	found, err := ReadSurvey(object)
	if err != nil || found.Version != "1.0" || !slices.Equal(found.Units, []string{"none-of-tofa.service"}) {
		t.Errorf("got %+v (%v)", found, err)
	}
	object, err = client.Do(Request{Operation: Survey, Type: "package", Key: "nope"})
	if err != nil {
		t.Fatal(err)
	}
	if found, err := ReadSurvey(object); found != nil || err != nil {
		t.Errorf("got %+v (%v), want nothing", found, err)
	}
	if _, err := client.Do(Request{Operation: Survey, Type: "file", Key: "/a"}); err == nil || !strings.Contains(err.Error(), "a file has nothing else") {
		t.Errorf("got %v, want an error", err)
	}
	if _, err := ReadSurvey(&resource.Object{Content: []byte("no")}); err == nil {
		t.Error("an unexpected survey was read")
	}
}
