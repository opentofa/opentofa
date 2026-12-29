// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each file of $FAKE/packages is an installed package. tool needs lib, that
// needs sub; nothing needs old.
const packageWorld = `cd "$FAKE/packages"
for name; do :; done
exists() { [ -f "$1" ]; }
unneeded() { exists old && echo old; exists tool || ! exists lib || echo lib; exists lib || ! exists sub || echo sub; }
after() { while [ "$1" != "$verb" ]; do shift; done; shift; echo "$*"; }
`

func TestBroughtPackages(t *testing.T) {
	for name, scripts := range map[string]map[string]string{
		"apt": {
			"dpkg-query": `case "$*" in
*--listfiles*) verb=--listfiles; for name in $(after "$@"); do echo "$FAKE/packages/$name"; done ;;
*Package*) echo "installed dpkg amd64 1"; echo "installed foreign i386 1"; echo "config-files gone amd64 1"; for name in *; do echo "installed $name amd64 1"; done ;;
*) [ "$name" = dpkg ] || exists "$name" || exit 1; echo "installed 1" ;;
esac`,
			"apt-get": `case " $* " in
*" autoremove "*) for name in $(unneeded); do echo "Remv $name [1]"; done ;;
*" --simulate "*) verb=remove; for name in $(after "$@"); do echo "Remv $name [1]"; done ;;
*) verb=remove; rm $(after "$@") ;;
esac`,
		},
		"dnf": {
			"dpkg-query": "exit 1",
			"rpm": `case "$*" in
*--test*) ;;
*FILENAMES*) for name; do case $name in -*|\[*) ;; *) echo "0 $FAKE/packages/$name" ;; esac; done ;;
*--all*) echo "rpm 1"; echo "gpg-pubkey 1"; for name in *; do echo "$name 1"; done ;;
*) [ "$name" = rpm ] || exists "$name" || exit 1; echo "$name 1" ;;
esac`,
			"dnf": `case " $* " in *" --unneeded "*) unneeded ;; *) verb=remove; rm $(after "$@") ;; esac; exit 0`,
		},
		"pacman": {
			"dpkg-query": "exit 1",
			"rpm":        "exit 1",
			"pacman": `case " $* " in
*" --list "*) verb=--quiet; for name in $(after "$@"); do echo "$FAKE/packages/$name"; done ;;
*" --unrequired "*) [ -n "$(unneeded)" ] || exit 1; unneeded ;;
*" --remove "*) verb=--noprogressbar; rm $(after "$@") ;;
*" --query ") echo "pacman 1"; for name in *; do echo "$name 1"; done ;;
*) [ "$name" = pacman ] || exists "$name" || { echo "error: package '$name' was not found" >&2; exit 1; }; echo "$name 1" ;;
esac; exit 0`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			for command, script := range scripts {
				scripts[command] = packageWorld + script + "\n"
			}
			dir := fakeCommands(t, scripts)
			packages := filepath.Join(dir, "packages")
			if err := os.Mkdir(packages, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"tool", "lib", "sub", "old", "used"} {
				write(t, filepath.Join(packages, name), name)
			}
			brought := []string{"lib", "sub", "used", "gone"}

			got, err := Package{}.ReadWith("/", "tool", brought)
			if err != nil || !maps.Equal(got.Brought, map[string]string{"lib": "1", "sub": "1", "used": "1"}) {
				t.Fatalf("got %+v (%v)", got, err)
			}
			if text := string(got.Content); strings.Count(text, "\n") != 4 || !strings.Contains(text, "/packages/lib\n") {
				t.Errorf("got the files %q", text)
			}
			if name == "apt" {
				if all, err := (Package{}).Installed("/"); err != nil || all["foreign:i386"] != "1" || all["gone"] != "" {
					t.Errorf("got %v (%v)", all, err)
				}
			}
			if left, err := (Package{}).Prune("/", brought, nil); err != nil || len(left) != 3 {
				t.Errorf("got %v (%v), want all to stay while tool needs them", left, err)
			}
			if err := (Package{}).Delete("/", "tool"); err != nil {
				t.Fatal(err)
			}
			left, err := Package{}.Prune("/", brought, nil)
			if err != nil || !maps.Equal(left, map[string]string{"used": "1"}) {
				t.Errorf("got %v (%v), want only used", left, err)
			}
			// What did not come with the package stays, even if nothing needs it.
			if entries, err := os.ReadDir(packages); err != nil || len(entries) != 2 {
				t.Errorf("got %v (%v), want old and used", entries, err)
			}
		})
	}
}
