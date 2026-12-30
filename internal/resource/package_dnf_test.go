// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeDnf knows the versions 1.0-1 and 2.0-1 of the package Tool_x. Its
// installed version is in $FAKE/version, and what a transaction adds in
// $FAKE/transaction.
func fakeDnf(t *testing.T) (dir string) {
	t.Helper()
	forgetLists()
	noteElsewhere(t)
	return fakeCommands(t, map[string]string{
		// A tool that does not manage the machine.
		"dpkg-query": "exit 1\n",
		"rpm": `for name; do :; done
case "$*" in
*"--test"*) [ ! -f "$FAKE/needed" ] || { echo "error: tool is needed by (installed) other" >&2; exit 1; }; exit ;;
esac
case "$*" in
*"--all"*) [ ! -f "$FAKE/version" ] || echo "Tool_x Tool_x-$(cat "$FAKE/version").x86_64"; exit ;;
esac
[ "$name" != rpm ] || { echo "rpm 4"; exit; }
[ "$name" = Tool_x ] && [ -f "$FAKE/version" ] || { echo "package $name is not installed"; exit 1; }
case "$*" in
*FILENAMES*) echo "0 $FAKE/program"; echo "64 $FAKE/log" ;;
*) echo "Tool_x $(cat "$FAKE/version")" ;;
esac
`,
		"dnf": `for name; do :; done
echo "$*" >>"$FAKE/log"
case " $* " in
*" repoquery "*) case $name in Tool_x) printf 'Tool_x 1.0-1\n\nTool_x 2.0-1\n' ;; webserver) echo "httpd 1" ;; esac ;;
*" --assumeno "*) printf 'Installing:\n Tool_x  x86_64  2.0-1\n'; cat "$FAKE/transaction" 2>/dev/null; echo "Operation aborted." >&2; exit 1 ;;
*" install "*) case $name in *-*) echo "${name#*-}" ;; *) echo 2.0-1 ;; esac >"$FAKE/version" ;;
*" remove "*) rm "$FAKE/version" ;;
esac
`,
	})
}

func TestDnfLifecycle(t *testing.T) {
	dir := fakeDnf(t)
	write(t, filepath.Join(dir, "program"), "hello")
	lifecycle(t, "Tool_x", "2.0-1", "1.0-1")

	write(t, filepath.Join(dir, "version"), "2.0-1")
	got, err := Package{}.Read("/", "Tool_x")
	if err != nil {
		t.Fatal(err)
	}
	// What the package owns without bringing it is left out.
	if text := string(got.Content); strings.Count(text, "\n") != 1 || !strings.HasSuffix(text, "/program\n") {
		t.Errorf("got the files %q", text)
	}
	log, err := os.ReadFile(filepath.Join(dir, "log"))
	if err != nil || strings.Count(string(log), " makecache\n") != 1 {
		t.Errorf("got %q (%v), want the lists to be updated once", log, err)
	}
}

func TestDnfRefusesOtherChanges(t *testing.T) {
	tests := []struct{ name, version, transaction, want string }{
		{"nope", "", "", "no package named nope"},
		{"webserver", "", "", "no package named webserver"},
		{"Tool_x", "3.0-1", "", "no version 3.0-1 of Tool_x, but 1.0-1, 2.0-1"},
		{"Tool_x", "", "     replacing  old.x86_64 1.0-1\n", "would also remove old.x86_64"},
	}
	for _, tt := range tests {
		t.Run(tt.name+tt.version, func(t *testing.T) {
			dir := fakeDnf(t)
			write(t, filepath.Join(dir, "transaction"), tt.transaction)
			arguments := map[string]string{"name": tt.name}
			if tt.version != "" {
				arguments["version"] = tt.version
			}
			wantRefused(t, dir, Package{}.Write("/", declared(arguments)), tt.want)
		})
	}
	dir := fakeDnf(t)
	write(t, filepath.Join(dir, "version"), "1.0-1")
	write(t, filepath.Join(dir, "needed"), "")
	if err := (Package{}).Delete("/", "Tool_x"); err == nil || !strings.Contains(err.Error(), "needed by") {
		t.Errorf("got %v, want the removal to be refused", err)
	}
}

func TestReplacedPackages(t *testing.T) {
	// The second one is how dnf 5 shows an update.
	plan := "Installing:\n new  x86_64 2 base\n     replacing  old.x86_64 1\nUpgrading:\n python3.12 x86_64 2 base\n   replacing python3.12 x86_64 1 base\n"
	if got := replacedPackages(plan); !slices.Equal(got, []string{"old.x86_64"}) {
		t.Errorf("got %v", got)
	}
}
