// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var purging = map[string]string{purgeOnDelete: "true"}

func TestPurgeIsAnOption(t *testing.T) {
	object := Package{}.Object(map[string]string{"name": "tool", "purge_on_delete": "true"})
	if _, ok := object.Attributes["purge_on_delete"]; ok || !Purges("package", object.Options) {
		t.Errorf("got %+v, want an option", object)
	}
	object = Package{}.Object(map[string]string{"name": "tool", "purge_on_delete": "false"})
	if _, ok := object.Attributes["purge_on_delete"]; ok || object.Options != nil {
		t.Errorf("got %+v, want the same as without the argument", object)
	}
	if Purges("service", purging) || Purges("package", nil) {
		t.Error("only a package that asks for it is purged")
	}
	if (Package{}).Arguments()["purge_on_delete"].Check("maybe") == "" {
		t.Error("maybe is accepted")
	}
}

// logOf returns what the fake commands were asked to do.
func logOf(t *testing.T, dir string) string {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(log)
}

// fakePurgingApt says what is in $FAKE/simulation. The package lib, which nothing
// needs, is installed while $FAKE/lib is there.
func fakePurgingApt(t *testing.T, simulation string) (dir string) {
	t.Helper()
	dir = fakeCommands(t, map[string]string{
		"dpkg-query": `cd "$FAKE" || exit 2
case "$*" in
*Package*) echo "installed dpkg amd64 1"; [ ! -f lib ] || echo "installed lib amd64 1" ;;
*) echo "installed 1" ;;
esac
`,
		"apt-get": `cd "$FAKE" || exit 2
echo "$*" >>log
case " $* " in
*" --simulate "*autoremove*) [ ! -f lib ] || echo "Remv lib [1]" ;;
*" --simulate "*) cat simulation ;;
*" purge lib "*) mv lib purged ;;
esac
`,
	})
	write(t, filepath.Join(dir, "simulation"), simulation)
	return dir
}

func TestAptPurge(t *testing.T) {
	tests := []struct {
		name, simulation string
		options          map[string]string
		want, refused    string
	}{
		{"purge", "Purg tool [1]\n", purging, " purge tool\n", ""},
		{"removal", "Remv tool [1]\n", nil, " remove tool\n", ""},
		// With a purge, apt purges all that it removes.
		{"another one needs it", "Purg other [1]\nPurg tool [1]\n", purging, "", "would also remove other"},
		{"unknown", "", purging, "", "no package named tool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakePurgingApt(t, tt.simulation)
			err := Package{}.DeleteWith("/", "tool", tt.options)
			log := logOf(t, dir)
			if tt.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tt.refused) || strings.Count(log, "\n") != 1 {
					t.Errorf("got %v after %q, want %q", err, log, tt.refused)
				}
				return
			}
			if err != nil || !strings.HasSuffix(log, tt.want) || strings.Count(log, "\n") != 2 {
				t.Errorf("got %q (%v), want %q", log, err, tt.want)
			}
		})
	}
}

func TestAptPurgesWhatCameWithThePackage(t *testing.T) {
	dir := fakePurgingApt(t, "Purg lib [1]\n")
	write(t, filepath.Join(dir, "lib"), "")
	if left, err := (Package{}).Prune("/", []string{"lib"}, purging); err != nil || len(left) != 0 {
		t.Errorf("got %v (%v), want nothing left", left, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "purged")); err != nil {
		t.Error("lib was not purged")
	}
}

func TestPacmanPurge(t *testing.T) {
	tests := []struct {
		name    string
		options map[string]string
		want    string
	}{
		{"purge", purging, "--remove --noconfirm --noprogressbar --nosave tool\n"},
		{"removal", nil, "--remove --noconfirm --noprogressbar tool\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeCommands(t, map[string]string{
				"dpkg-query": "exit 1\n",
				"rpm":        "exit 1\n",
				"pacman":     "case \"$*\" in *--query*) echo 'pacman 7' ;; *) echo \"$*\" >>\"$FAKE/log\" ;; esac\n",
			})
			err := Package{}.DeleteWith("/", "tool", tt.options)
			if log := logOf(t, dir); err != nil || log != tt.want {
				t.Errorf("got %q (%v), want %q", log, err, tt.want)
			}
		})
	}
}

func TestDnfPurge(t *testing.T) {
	tests := []struct {
		name    string
		options map[string]string
		kept    bool
	}{
		{"purge", purging, false},
		{"removal", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeCommands(t, map[string]string{
				"dpkg-query": "exit 1\n",
				"rpm": `case "$*" in
*FILEDIGESTS*) for name in changed again same; do echo "17 00 $FAKE/$name"; done ;;
*--erase*) ;;
*) echo "rpm 4" ;;
esac
`,
				// rpm keeps the files that were changed.
				"dnf": `cd "$FAKE" || exit 2
mv changed changed.rpmsave
mv again again.rpmsave
`,
			})
			for _, name := range []string{"changed", "again", "again.rpmsave", "same", "same.rpmsave", "foreign.rpmsave"} {
				write(t, filepath.Join(dir, name), name)
			}
			if err := (Package{}).DeleteWith("/", "tool", tt.options); err != nil {
				t.Fatal(err)
			}
			// What this removal did not make stays.
			for name, want := range map[string]bool{"changed.rpmsave": tt.kept, "again.rpmsave": tt.kept, "same.rpmsave": true, "foreign.rpmsave": true} {
				if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
					t.Errorf("%s: got there %t, want %t", name, err == nil, want)
				}
			}
		})
	}
}
