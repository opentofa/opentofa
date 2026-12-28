// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCron(t *testing.T) {
	root := t.TempDir()
	backup := Cron{}.Object(map[string]string{"name": "backup", "schedule": "0  3 * * 1-5", "command": "date +%F  >> /var/log/x"})
	if err := (Cron{}).Write(root, backup); err == nil || !strings.Contains(err.Error(), "install cron") {
		t.Errorf("got %v, want cron to be missing", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "etc", "cron.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	daily := Cron{}.Object(map[string]string{"name": "backup", "schedule": "@daily", "user": "app", "command": "true"})
	for want, line := range map[*Object]string{
		backup: "0 3 * * 1-5 root date +\\%F  >> /var/log/x\n",
		daily:  "@daily app true\n",
	} {
		if err := (Cron{}).Write(root, want); err != nil {
			t.Fatal(err)
		}
		if got, err := (Cron{}).Read(root, "backup"); err != nil || !got.Equal(want) {
			t.Errorf("got %+v (%v), want %+v", got, err, want)
		}
		if text, err := os.ReadFile(filepath.Join(root, cronPath("backup"))); err != nil || !strings.HasSuffix(string(text), line) {
			t.Errorf("got %q (%v), want %q", text, err, line)
		}
	}
	for _, text := range []string{"* * * * * root a\n* * * * * root b\n", "nothing\n", ""} {
		write(t, filepath.Join(root, cronPath("backup")), text)
		if _, err := (Cron{}).Read(root, "backup"); err == nil {
			t.Errorf("%q is taken for one command", text)
		}
	}
	if err := (Cron{}).Delete(root, "backup"); err != nil {
		t.Fatal(err)
	}
	if got, err := (Cron{}).Read(root, "backup"); err != nil || got != nil {
		t.Errorf("got %+v (%v), want nothing", got, err)
	}
	arguments := Cron{}.Arguments()
	if arguments["schedule"].Check("* * * *") == "" || arguments["name"].Check("a.b") == "" {
		t.Error("a file that cron ignores is accepted")
	}
}
