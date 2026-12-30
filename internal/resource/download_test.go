// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownload(t *testing.T) {
	// The fake server has one file, $FAKE/served.
	dir := fakeCommands(t, map[string]string{"curl": `echo "$*" >>"$FAKE/log"
while [ "$1" != --output ]; do shift; done
cp "$FAKE/served" "$2"
`})
	write(t, filepath.Join(dir, "served"), "v1")
	path := filepath.Join(t.TempDir(), "tool")
	sum := func(text string) string {
		got, err := sumOf(strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := func(content, mode string) *Object {
		return Download{}.Object(map[string]string{"path": path, "url": "https://example.com/tool", "sha256": sum(content), "mode": mode})
	}
	if got, err := (Download{}).Read("/", path); err != nil || got != nil {
		t.Fatalf("got %v (%v), want no file", got, err)
	}
	// The second one only changes the permissions: nothing is fetched.
	for _, mode := range []string{"0644", "0755"} {
		if err := (Download{}).Write("/", want("v1", mode)); err != nil {
			t.Fatal(err)
		}
		if got, err := (Download{}).Read("/", path); err != nil || !got.Satisfies(want("v1", mode)) {
			t.Errorf("got %+v (%v), want %+v", got, err, want("v1", mode))
		}
	}
	if log, err := os.ReadFile(filepath.Join(dir, "log")); err != nil || strings.Count(string(log), "\n") != 1 {
		t.Errorf("got %q (%v), want one download", log, err)
	}

	write(t, filepath.Join(dir, "served"), "altered")
	if err := (Download{}).Write("/", want("v2", "0644")); err == nil || !strings.Contains(err.Error(), "not the declared one") {
		t.Errorf("got %v, want the file to be refused", err)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "v1" {
		t.Errorf("got %q (%v), want the former file", content, err)
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Errorf("got %v (%v), want no temporary file", entries, err)
	}
}

func TestDownloadArguments(t *testing.T) {
	arguments := Download{}.Arguments()
	for value, valid := range map[string]bool{"https://a/b": true, "file:///etc/passwd": false, "--config": false, "http://a b": false} {
		if got := arguments["url"].Check(value) == ""; got != valid {
			t.Errorf("url %q: got valid %t, want %t", value, got, valid)
		}
	}
	if arguments["sha256"].Check("abc") == "" {
		t.Error("a short sum is accepted")
	}
}
