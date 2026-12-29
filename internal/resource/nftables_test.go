// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNftables(t *testing.T) {
	rules, loaded, units := nftablesRules, nftablesLoaded, systemdUnits
	t.Cleanup(func() { nftablesRules, nftablesLoaded, systemdUnits = rules, loaded, units })
	work := t.TempDir()
	nftablesRules, nftablesLoaded, systemdUnits = filepath.Join(work, "rules"), filepath.Join(work, "loaded"), t.TempDir()
	// The fake nft keeps the table in $FAKE/table and shows it in capitals.
	dir := fakeCommands(t, map[string]string{
		"nft": `case "$*" in
"--stateless list table inet demo") [ -f "$FAKE/table" ] || { echo "Error: No such file or directory" >&2; exit 1; }; grep -q dynamic "$FAKE/table" && cat "$FAKE/table" "$FAKE/elements" || tr a-z A-Z <"$FAKE/table" ;;
"--stateless --terse list table inet demo") cat "$FAKE/table" ;;
"--check --file "*) ! grep -q wrong "$3" || { echo "syntax error" >&2; exit 1; } ;;
"--file "*) cp "$2" "$FAKE/table" ;;
"delete table inet demo") rm "$FAKE/table" ;;
*) exit 9 ;;
esac
`,
		"systemctl": `echo "$*" >>"$FAKE/log"` + "\n",
	})
	table := func(rules string) *Object {
		return Nftables{}.Object(map[string]string{"table": "inet demo", "rules": rules})
	}
	read := func() *Object {
		t.Helper()
		object, err := Nftables{}.Read("/", "inet demo")
		if err != nil {
			t.Fatal(err)
		}
		return object
	}
	if got := read(); got != nil {
		t.Fatalf("got %+v, want no table", got)
	}
	for _, text := range []string{"chain a {}\n", "chain b {}"} {
		if err := (Nftables{}).Write("/", table(text)); err != nil {
			t.Fatal(err)
		}
		if got := read(); !got.Equal(table(text)) {
			t.Errorf("got %q, want what was written, %q", got.Content, text)
		}
	}
	if err := (Nftables{}).Write("/", table("wrong")); err == nil || !strings.Contains(err.Error(), "syntax error") {
		t.Errorf("got %v, want the message of nft", err)
	}
	if got := read(); !got.Equal(table("chain b {}")) {
		t.Errorf("got %q, want the former rules", got.Content)
	}

	// Rules that fill a set do not change the table.
	dynamic := table("set callers {\n\tflags dynamic,timeout\n}")
	write(t, filepath.Join(dir, "elements"), "")
	if err := (Nftables{}).Write("/", dynamic); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "elements"), "elements = { 192.0.2.1 }")
	if got := read(); !got.Equal(dynamic) {
		t.Errorf("got %q, want the table without what its rules added", got.Content)
	}

	// Someone changes the table that is loaded.
	write(t, filepath.Join(dir, "table"), "chain other {}")
	if got := read(); string(got.Content) != "CHAIN OTHER {}" {
		t.Errorf("got %q, want what is loaded", got.Content)
	}
	for range 2 {
		if err := (Nftables{}).Delete("/", "inet demo"); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(); got != nil {
		t.Errorf("got %+v, want no table", got)
	}
	if left, err := filepath.Glob(filepath.Join(work, "*", "*")); err != nil || len(left) > 0 {
		t.Errorf("got %v (%v), want no file", left, err)
	}
	if left, err := os.ReadDir(systemdUnits); err != nil || len(left) > 0 {
		t.Errorf("got %v (%v), want no service", left, err)
	}
	if log, err := os.ReadFile(filepath.Join(dir, "log")); err != nil || !strings.Contains(string(log), "enable "+nftablesUnit) || !strings.Contains(string(log), "disable "+nftablesUnit) {
		t.Errorf("got %q (%v), want the service enabled then disabled", log, err)
	}
}
