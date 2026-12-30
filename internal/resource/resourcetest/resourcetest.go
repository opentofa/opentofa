// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package resourcetest is a machine for the tests, whose package was configured
// by hand. Its files are in a directory, and scripts replace its commands.
package resourcetest

import (
	"crypto/md5"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Families are the package managers that a machine can have.
var Families = []string{"apt", "dnf", "pacman"}

// owners is what each package has: tool needs tool-common, made from the same
// source, and other is foreign.
var owners = [][2]string{
	{"tool", "/usr/bin/tool"},
	{"tool", "/usr/lib/systemd/system/tool.service"},
	{"tool", "/usr/lib/systemd/system/alias.service"},
	{"tool", "/usr/lib/systemd/system/helper.service"},
	{"tool", "/usr/lib/systemd/system/tool@.service"},
	{"tool", "/usr/lib/systemd/system/tool.target"},
	{"tool", "/etc/shared"},
	{"tool", "/etc/shared/tool"},
	{"tool-common", "/etc/tool"},
	{"tool-common", "/etc/tool/conf.d"},
	{"tool-common", "/etc/tool/gone.conf"},
	{"tool-common", "/etc/tool/same.conf"},
	{"tool-common", "/etc/tool/tool.conf"},
	{"other", "/etc/shared"},
	{"other", "/etc/tool/conf.d/other.conf"},
	{"other", "/etc/tool/other.d"},
	{"other", "/usr/lib/systemd/system/other.service"},
}

// New makes the files of a machine, and puts its commands in place of those of
// this computer. The machine has a package named tool, and its service.
func New(t *testing.T, family string) (root string) {
	t.Helper()
	install(t, commands(t)[family])
	root = t.TempDir()
	files := []struct {
		path, content string
		mode          os.FileMode
	}{
		{"/etc/passwd", fmt.Sprintf("root:x:%d:0::/:/bin/sh\n", os.Getuid()), 0o644},
		{"/etc/group", fmt.Sprintf("web:x:%d:\n", os.Getgid()), 0o644},
		{"/etc/shared/tool", "changed\n", 0o644},
		{"/etc/shared/added", "of the machine\n", 0o644},
		{"/etc/tool/same.conf", "same\n", 0o644},
		{"/etc/tool/tool.conf", "changed\n", 0o640},
		{"/etc/tool/conf.d/site.conf", "a\nb", 0o644},
		{"/etc/tool/conf.d/password.conf", "hunter2\n\n", 0o644},
		{"/etc/tool/conf.d/other.conf", "of the other one\n", 0o644},
		{"/etc/tool/conf.d/old.conf.dpkg-old", "old\n", 0o644},
		{"/etc/tool/other.d/added", "of the other one\n", 0o644},
		{"/etc/tool/new/a.conf", "a\n", 0o644},
		{"/etc/tool/closed/b.conf", "b\n", 0o644},
		{"/etc/tool/blob", "a\x00b", 0o644},
		{"/etc/tool/big", strings.Repeat("a", 256*1024+1), 0o644},
		{"/etc/tool/none", "", 0},
		{"/etc/tool/latin\xe9", "a\n", 0o644},
		{"/etc/systemd/system/tool.service.d/limits.conf", "[Service]\n", 0o644},
		{"/etc/systemd/system/other.service.d/limits.conf", "[Service]\n", 0o644},
		{"/usr/lib/systemd/system/tool.service", "[Service]\n[Install]\n", 0o644},
		{"/usr/lib/systemd/system/helper.service", "[Service]\n# [Install]\n", 0o644},
	}
	for _, file := range files {
		path := filepath.Join(root, file.path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, path, file.content)
		if err := os.Chmod(path, file.mode); err != nil {
			t.Fatal(err)
		}
	}
	// The files of a link are not those of the package.
	outside := t.TempDir()
	write(t, filepath.Join(outside, "outside"), "")
	for path, target := range map[string]string{"/etc/tool/outside": outside, "/usr/lib/systemd/system/alias.service": "tool.service"} {
		if err := os.Symlink(target, filepath.Join(root, path)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(root, "/etc/tool/pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "/etc/tool/closed"), 0o750); err != nil {
		t.Fatal(err)
	}
	return root
}

// install puts scripts in place of the commands of a machine.
func install(t *testing.T, scripts map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// commands returns the commands of each family.
func commands(t *testing.T) map[string]map[string]string {
	t.Helper()
	dir := t.TempDir()
	// show makes a command that shows a text.
	show := func(name, text string) string {
		write(t, filepath.Join(dir, name), text)
		return "cat '" + filepath.Join(dir, name) + "'"
	}
	var dpkg, lines strings.Builder
	last := ""
	for _, one := range owners {
		if one[0] != last {
			fmt.Fprintf(&dpkg, "\n%s\n", one[0])
		}
		last = one[0]
		fmt.Fprintf(&dpkg, " %s\n", one[1])
		fmt.Fprintf(&lines, "%s %s\n", one[0], one[1])
	}
	zeros := strings.Repeat("0", 32)
	const (
		chroot = "shift; exec \"$@\"\n"
		// Only the service of the package is known.
		systemctl = `for name; do :; done
case "$1 $name" in
"show tool") printf 'LoadState=loaded\nActiveState=active\nUnitFileState=enabled\n' ;;
show*) printf 'LoadState=not-found\nActiveState=inactive\nUnitFileState=\n' ;;
*) exit 1 ;;
esac
`
	)
	return map[string]map[string]string{
		"apt": {"chroot": chroot, "systemctl": systemctl, "dpkg-query": `for name; do :; done
case "$*" in
*Conffiles*" tool tool-common") ` + show("conffiles", "\n /etc/shared/tool "+zeros+"\n /etc/tool/gone.conf "+zeros+
			"\n /etc/tool/same.conf "+fmt.Sprintf("%x", md5.Sum([]byte("same\n")))+" obsolete\n /etc/tool/tool.conf "+zeros+"\n") + ` ;;
*Depends*) ` + show("depends", "installed\ttool\ttool\tlibc (>= 1),debconf | tool-common:any (= 2)\ninstalled\ttool-common\ttool\t,tool\n"+
			"installed\ttool-doc\ttool\t,\ninstalled\tlibc\tlibc\t,\nconfig-files\tdebconf\ttool\t,\n") + ` ;;
*db-fsys*) ` + show("dpkg", dpkg.String()) + ` ;;
"--listfiles tool") ` + show("files", "/etc/shared/tool\n") + ` ;;
*) case $name in dpkg|tool) echo "installed 1.0" ;; *) echo "no packages found" >&2; exit 1 ;; esac ;;
esac
`},
		"dnf": {"chroot": chroot, "systemctl": systemctl, "dpkg-query": "exit 1\n", "rpm": `for name; do :; done
case "$*" in
*REQUIRENAME*) ` + show("requires", "tool\ttool-1.src.rpm\t/bin/sh\ntool\ttool-1.src.rpm\ttool-common\n"+
			"tool-common\ttool-1.src.rpm\ttool\ntool-doc\ttool-1.src.rpm\ttool\n") + ` ;;
*FILEDIGESTS*" tool tool-common") ` + show("digests", "0  /etc/tool\n17 "+zeros+zeros+" /etc/shared/tool\n17 "+zeros+zeros+" /etc/tool/gone.conf\n"+
			"25 "+zeros+zeros+" /etc/tool/may be missing\n65  /etc/tool/ghost\n17 "+fmt.Sprintf("%x", sha256.Sum256([]byte("same\n")))+" /etc/tool/same.conf\n"+
			"17 "+zeros+zeros+" /etc/tool/tool.conf\n") + ` ;;
*--all*FILENAMES*) ` + show("rpm", lines.String()) + ` ;;
*FILEFLAGS*" tool") ` + show("rpm-files", "17 /etc/shared/tool\n") + ` ;;
*) case $name in rpm|tool) echo "$name 1.0" ;; *) echo "package $name is not installed"; exit 1 ;; esac ;;
esac
`},
		// Its packages are not split, and its directories end with a slash.
		"pacman": {"chroot": chroot, "systemctl": systemctl, "dpkg-query": "exit 1\n", "rpm": "exit 1\n", "pacman": `for name; do :; done
case "$*" in
*"--info --info tool") ` + show("info", "Name            : tool\nDescription     : its backup [modified]\nBackup Files    : /etc/shared/tool [modified]\n"+
			"                  /etc/tool/gone.conf [missing]\n                  /etc/tool/same.conf [unmodified]\n                  /etc/tool/tool.conf [modified]\n"+
			"Extended Data   : pkgtype=pkg\n") + ` ;;
*"--list --quiet tool") ` + show("pacman-files", "/etc/shared/\n/etc/shared/tool\n") + ` ;;
*--list) ` + show("pacman", strings.NewReplacer("tool-common ", "tool ", "conf.d\n", "conf.d/\n").Replace(lines.String())) + ` ;;
*) case $name in pacman|tool) echo "$name 1.0" ;; *) echo "error: package '$name' was not found" >&2; exit 1 ;; esac ;;
esac
`},
	}
}
