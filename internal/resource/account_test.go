// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeAccounts keeps the accounts in $FAKE/passwd and $FAKE/group, and writes
// the commands that change them in $FAKE/log.
func fakeAccounts(t *testing.T) (dir string) {
	t.Helper()
	log := `echo "$(basename "$0") $*" >>"$FAKE/log"` + "\n"
	scripts := map[string]string{"getent": `[ $# = 1 ] && exec cat "$FAKE/$1"
grep "^$2:" "$FAKE/$1" || exit 2
`}
	for _, name := range []string{"useradd", "usermod", "userdel", "groupadd", "groupmod", "groupdel"} {
		scripts[name] = log
	}
	dir = fakeCommands(t, scripts)
	write(t, filepath.Join(dir, "passwd"), "app:x:990:980:The app:/srv/app:/usr/sbin/nologin\n")
	write(t, filepath.Join(dir, "group"), "app:x:980:\nweb:x:981:other,app\nadm:x:4:app\napply:x:5:apple\n")
	return dir
}

func TestAccounts(t *testing.T) {
	object := func(kind Type, arguments ...string) *Object {
		values := map[string]string{}
		for i := 0; i < len(arguments); i += 2 {
			values[arguments[i]] = arguments[i+1]
		}
		return kind.Object(values)
	}
	app := object(User{}, "name", "app", "uid", "990", "group", "app", "groups", "adm,web",
		"home", "/srv/app", "shell", "/usr/sbin/nologin", "comment", "The app")
	dir := fakeAccounts(t)
	if got, err := (User{}).Read("/", "app"); err != nil || !got.Equal(app) {
		t.Errorf("got %+v (%v), want %+v", got, err, app)
	}
	if got, err := (Group{}).Read("/", "web"); err != nil || !got.Equal(object(Group{}, "name", "web", "gid", "981")) {
		t.Errorf("got %+v (%v)", got, err)
	}
	for _, kind := range []Type{User{}, Group{}} {
		if got, err := kind.Read("/", "none"); err != nil || got != nil {
			t.Errorf("got %+v (%v), want no account", got, err)
		}
	}

	tests := []struct {
		name   string
		change func() error
		want   string
	}{
		{"new user", func() error { return User{}.Write("/", object(User{}, "name", "new", "groups", "web")) }, "useradd --groups web --create-home new"},
		{"new system user", func() error {
			return User{}.Write("/", object(User{}, "name", "new", "system", "true", "home", "/nonexistent"))
		}, "useradd --home /nonexistent --system --no-create-home new"},
		{"changed user", func() error { return User{}.Write("/", object(User{}, "name", "app", "uid", "990", "groups", "")) }, "usermod --groups  app"},
		{"same user", func() error { return User{}.Write("/", app) }, ""},
		{"removed user", func() error { return User{}.Delete("/", "app") }, "userdel app"},
		{"absent user", func() error { return User{}.Delete("/", "none") }, ""},
		{"new group", func() error { return Group{}.Write("/", object(Group{}, "name", "new", "gid", "7", "system", "true")) }, "groupadd --gid 7 --system new"},
		{"changed group", func() error { return Group{}.Write("/", object(Group{}, "name", "web", "gid", "7")) }, "groupmod --gid 7 web"},
		{"removed group", func() error { return Group{}.Delete("/", "web") }, "groupdel web"},
		{"absent group", func() error { return Group{}.Delete("/", "none") }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.change(); err != nil {
				t.Fatal(err)
			}
			log, _ := os.ReadFile(filepath.Join(dir, "log"))
			_ = os.Remove(filepath.Join(dir, "log"))
			if got := strings.TrimSpace(string(log)); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
