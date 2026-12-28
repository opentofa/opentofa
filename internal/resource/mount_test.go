// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMount(t *testing.T) {
	table, info := fstab, mountInfo
	t.Cleanup(func() { fstab, mountInfo = table, info })
	work := t.TempDir()
	fstab, mountInfo = filepath.Join(work, "fstab"), filepath.Join(work, "mountinfo")
	const system = "# The system.\nUUID=1 / ext4 defaults 0 1\n"
	write(t, fstab, system)
	write(t, mountInfo, "")
	t.Setenv("INFO", mountInfo)
	dir := fakeCommands(t, map[string]string{
		"mount":     `[ ! -f "$FAKE/broken" ] || { rm "$FAKE/broken"; echo "wrong fs type" >&2; exit 32; }; echo "1 1 0:1 / $2 rw" >"$INFO"` + "\n",
		"umount":    `[ ! -f "$FAKE/busy" ] || { echo "target is busy" >&2; exit 32; }; : >"$INFO"` + "\n",
		"systemctl": "\n",
	})
	read := func() *Object {
		t.Helper()
		object, err := Mount{}.Read("/", "/srv")
		if err != nil {
			t.Fatal(err)
		}
		return object
	}
	if got := read(); got != nil {
		t.Fatalf("got %+v, want no mount", got)
	}
	disk := Mount{}.Object(map[string]string{"path": "/srv", "source": "/dev/vdb", "type": "ext4"})
	memory := Mount{}.Object(map[string]string{"path": "/srv", "source": "tmpfs", "type": "tmpfs", "options": "size=1m,nofail"})
	for _, want := range []*Object{disk, memory} {
		if err := (Mount{}).Write("/", want); err != nil {
			t.Fatal(err)
		}
		if got := read(); !got.Equal(want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	}
	const line = "tmpfs /srv tmpfs size=1m,nofail 0 0\n"
	// In this order: what makes the second one fail stays.
	for _, failure := range [][2]string{{"broken", "wrong fs type"}, {"busy", "target is busy"}} {
		file, message := failure[0], failure[1]
		write(t, filepath.Join(dir, file), "")
		if err := (Mount{}).Write("/", disk); err == nil || !strings.Contains(err.Error(), message) {
			t.Errorf("got %v, want %q", err, message)
		}
		if got := read(); !got.Equal(memory) {
			t.Errorf("%s: got %+v, want the former mount", file, got)
		}
		if text, err := os.ReadFile(fstab); err != nil || string(text) != system+line {
			t.Errorf("%s: got %q (%v), want the former lines", file, text, err)
		}
	}
	if err := os.Remove(filepath.Join(dir, "busy")); err != nil {
		t.Fatal(err)
	}
	if err := (Mount{}).Delete("/", "/srv"); err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile(fstab); err != nil || string(text) != system {
		t.Errorf("got %q (%v), want the lines of the system", text, err)
	}
	if got := read(); got != nil {
		t.Errorf("got %+v, want no mount", got)
	}
}
