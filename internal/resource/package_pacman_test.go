// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"path/filepath"
	"strings"
	"testing"
)

// fakePacman knows the version 2.0-1 of the package tool, that also provides
// sh. Its installed version is in $FAKE/version.
func fakePacman(t *testing.T) (dir string) {
	t.Helper()
	noteElsewhere(t)
	return fakeCommands(t, map[string]string{
		// Tools that do not manage the machine.
		"dpkg-query": "exit 1\n",
		"rpm":        "echo 'package rpm is not installed'; exit 1\n",
		"pacman": `for name; do :; done
case " $* " in
" --query " | *" --explicit "*) [ ! -f "$FAKE/version" ] || echo "tool $(cat "$FAKE/version")" ;;
*" --query "*)
  [ "$name" != pacman ] || { echo "pacman 7"; exit; }
  case $name in tool|sh) [ -f "$FAKE/version" ] ;; *) false ;; esac || { echo "error: package '$name' was not found" >&2; exit 1; }
  case " $* " in *" --list "*) printf '/usr/\n%s\n' "$FAKE/program" ;; *) echo "tool $(cat "$FAKE/version")" ;; esac ;;
*" --print "*) case $name in tool|sh) printf 'dependency 1-1\ntool 2.0-1\n' ;; *) echo "error: target not found: $name" >&2; exit 1 ;; esac ;;
*" --sync "*) [ ! -f "$FAKE/gone" ] || { echo "error: failed retrieving file 'tool'" >&2; exit 1; }; echo 2.0-1 >"$FAKE/version" ;;
*" --remove "*) rm "$FAKE/version" ;;
esac
`,
	})
}

func TestPacmanLifecycle(t *testing.T) {
	dir := fakePacman(t)
	lifecycle(t, "tool", "2.0-1", "")

	write(t, filepath.Join(dir, "version"), "2.0-1")
	write(t, filepath.Join(dir, "program"), "hello")
	got, err := Package{}.Read("/", "tool")
	if err != nil {
		t.Fatal(err)
	}
	if text := string(got.Content); strings.Count(text, "\n") != 1 || !strings.HasSuffix(text, "/program\n") {
		t.Errorf("got the files %q", text)
	}
	if got, err := (Package{}).Read("/", "sh"); err != nil || got != nil {
		t.Errorf("got %+v (%v), want nothing for what a package provides", got, err)
	}
}

func TestPacmanRefusesOtherChanges(t *testing.T) {
	tests := []struct{ test, name, version, want string }{
		{"unknown", "nope", "", "pacman -Syu"},
		{"provided by another one", "sh", "", "no package named sh"},
		{"another version", "tool", "1.0-1", "only has the version 2.0-1 of tool"},
		{"old lists", "tool", "2.0-1", "pacman -Syu"},
	}
	for _, tt := range tests {
		t.Run(tt.test, func(t *testing.T) {
			dir := fakePacman(t)
			if tt.test == "old lists" {
				write(t, filepath.Join(dir, "gone"), "")
			}
			arguments := map[string]string{"name": tt.name}
			if tt.version != "" {
				arguments["version"] = tt.version
			}
			wantRefused(t, dir, Package{}.Write("/", declared(arguments)), tt.want)
		})
	}
}

func TestNoPackageManager(t *testing.T) {
	fakeCommands(t, map[string]string{"dpkg-query": "exit 1\n", "rpm": "exit 1\n", "pacman": "echo 'was not found' >&2; exit 1\n"})
	if _, err := (Package{}).Read("/", "tool"); err == nil || !strings.Contains(err.Error(), "neither dpkg") {
		t.Errorf("got %v, want no package manager", err)
	}
}
