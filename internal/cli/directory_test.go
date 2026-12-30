// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"strings"
	"testing"
)

// TestDirectoryAsAnArgument checks that each command that is given a directory, as tofu
// takes none, tells what to type instead.
func TestDirectoryAsAnArgument(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := "live/web"
	makeDirectories(t, dir, "a b")
	arguments := map[string][]string{
		"discover": {"web1"}, "force-unlock": {"a"}, "import": {"file.a", "b"},
		"providers mirror": {"target"}, "run": {"action.command.a"}, "state mv": {"file.a", "file.b"},
		"state push": {"file"}, "state replace-provider": {"a", "b"}, "state show": {"file.a"}, "taint": {"file.a"},
		"untaint": {"file.a"}, "workspace delete": {"a"}, "workspace new": {"a"}, "workspace select": {"a"},
	}
	takePaths := map[string]bool{"completion": true, "fmt": true, "login": true, "logout": true, "validate": true}
	for _, one := range allCommands() {
		if one.run == nil || takePaths[one.name] {
			continue
		}
		line := append(strings.Fields(one.name), arguments[one.name]...)
		_, stderr := run(t, ExitUsage, "", append(line, dir)...)
		wantContains(t, stderr, " takes no directory. To work on live/web: tofa -chdir=live/web "+strings.Join(line, " ")+"\n")
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"plan", "a b"}, "tofa '-chdir=a b' plan\n"},
		{[]string{"-chdir=live", "plan", "web"}, "tofa -chdir=live/web plan\n"},
		{[]string{"-chdir=live", "plan", "../a b"}, "tofa '-chdir=a b' plan\n"},
		{[]string{"-chdir=live", "plan", ".."}, "To work on ..: tofa plan\n"},
		{[]string{"plan", "-out", "a.plan", dir, "-json"}, "tofa -chdir=live/web plan -out a.plan -json\n"},
		{[]string{"plan", "-target=file.a[\"b\"]", dir}, "tofa -chdir=live/web plan '-target=file.a[\"b\"]'\n"},
		{[]string{"state", "list", "file.a", dir}, "tofa -chdir=live/web state list file.a\n"},
		{[]string{"state", "rm", dir}, "tofa -chdir=live/web state rm\n"},
		{[]string{"apply", "-var", "a=hunter2", "-var=b=hunter2", "--var=c=hunter2", dir}, "apply -var a=... -var=b=... -var=c=...\n"},
	} {
		_, stderr := run(t, ExitUsage, "", tt.args...)
		wantContains(t, stderr, tt.want)
		if strings.Contains(stderr, "hunter2") {
			t.Errorf("%v: got the value of a variable in %q", tt.args, stderr)
		}
	}
}
