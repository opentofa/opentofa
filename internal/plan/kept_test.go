// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

func ignoring(list string) string { return "lifecycle { ignore_changes = " + list + " }" }

// withoutFolder removes from a text the temporary folder of the test, whose name
// is random and may contain anything.
func (l *lab) withoutFolder(text string) string {
	return strings.ReplaceAll(text, filepath.Dir(l.files)+string(filepath.Separator), "")
}

func (l *lab) wantNotShown(plan *Plan, hidden ...string) {
	l.Helper()
	text := l.withoutFolder(l.shown(plan))
	for _, one := range hidden {
		if strings.Contains(text, one) {
			l.Errorf("got:\n%s\nwant no %q in it", text, one)
		}
	}
}

func (l *lab) wantMode(name string, want os.FileMode) {
	l.Helper()
	info, err := os.Stat(l.path(name))
	l.check(err)
	if info.Mode().Perm() != want {
		l.Errorf("%s: got the mode %o, want %o", name, info.Mode().Perm(), want)
	}
}

func TestIgnoredContent(t *testing.T) {
	l := newLab(t)
	other := l.file("b", "b", "b\n", "")
	declared := func(content, more string) []string {
		return []string{l.file("a", "a", content, more+"\n  "+ignoring("[content]")), other, l.logs()}
	}
	l.apply(l.want([]string{"file.a: create", "file.b: create", "action.command.log: run"}, declared("one\n", "")...))
	l.wantFile("a", "one\n")
	l.wantRuns(1)

	// Neither the configuration nor the machine makes a change, nor triggers.
	l.want(nil, declared("two\n", "")...)
	l.overwrite("by hand\n")
	l.want(nil, declared("two\n", "")...)

	// The change of another argument keeps what is on the machine, even what is
	// written between the plan and the apply.
	plan := l.want([]string{"file.a: update", "action.command.log: run"}, declared("two\n", `mode = "0600"`)...)
	l.wantShown(plan, "mode: 0644 -> 0600")
	l.wantNotShown(plan, "drift", "one", "two", "by hand", "content", "overwritten")
	l.overwrite("by hand again\n")
	l.apply(plan)
	l.wantFile("a", "by hand again\n")
	l.wantMode("a", 0o600)
	l.wantRuns(2)

	// What is not ignored is still followed.
	l.check(os.Chmod(l.path("a"), 0o640))
	l.overwrite("later\n")
	plan = l.want([]string{"file.a: update", "action.command.log: run"}, declared("two\n", `mode = "0600"`)...)
	l.wantShown(plan, "drift: changed outside of tofa\n    mode: 0600 -> 0640\n  mode: 0640 -> 0600\n")
	l.wantNotShown(plan, "sha256", "later")
	l.apply(plan)
	l.wantFile("a", "later\n")

	// The state has what is on the machine: once nothing is ignored, the plan tells
	// the difference with it.
	plan = l.want([]string{"file.a: update", "action.command.log: run"}, l.file("a", "a", "two\n", `mode = "0600"`), other, l.logs())
	l.wantShown(plan, "-later", "+two")
	l.wantNotShown(plan, "drift")

	// An object that is gone is made as declared.
	l.check(os.Remove(l.path("a")))
	plan = l.want([]string{"file.a: create", "action.command.log: run"}, declared("three\n", "")...)
	l.wantShown(plan, "drift: deleted outside of tofa", "+three")
	l.apply(plan)
	l.wantFile("a", "three\n")

	l.overwrite("last\n")
	plan = l.want([]string{"file.a: delete"}, other)
	l.wantShown(plan, "will be deleted", "+last")
	l.apply(plan)
	l.wantNoFile("a")
}

func TestStateHasWhatIsIgnored(t *testing.T) {
	l := newLab(t)
	ignored := l.file("a", "a", "one\n", ignoring("[content]"))
	l.apply(l.want([]string{"file.a: create"}, ignored))
	l.overwrite("by hand\n")
	// Nothing was applied since: the change is still told as a drift.
	plan := l.want([]string{"file.a: update"}, l.file("a", "a", "one\n", ""))
	l.wantShown(plan, "drift: changed outside of tofa", "-by hand", "+one")

	// An apply for something else records it.
	l.apply(l.want([]string{"file.b: create"}, ignored, l.file("b", "b", "", "")))
	l.wantNotShown(l.want([]string{"file.a: update"}, l.file("a", "a", "one\n", ""), l.file("b", "b", "", "")), "drift")
}

func TestAnotherChangeOutsideStillStopsTheApply(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", ignoring("[content]"))))
	plan := l.want([]string{"file.a: update"}, l.file("a", "a", "one\n", `mode = "0600"`+"\n  "+ignoring("[content]")))
	l.check(os.Chmod(l.path("a"), 0o640))
	if err := l.try(plan); err == nil || !strings.Contains(err.Error(), "changed since the plan was made") {
		t.Errorf("got %v, want the change to be refused", err)
	}
	l.wantMode("a", 0o640)
}

func TestIgnoredArgumentOfAnExistingObject(t *testing.T) {
	l := newLab(t)
	l.overwrite("there\n")
	plan := l.want([]string{"file.a: update"}, l.file("a", "a", "one\n", `mode = "0600"`+"\n  "+ignoring("[content]")))
	l.wantNotShown(plan, "overwritten", "there")
	plan = l.want([]string{"file.a: adopt"}, l.file("a", "a", "one\n", ignoring("[content]")))
	l.wantShown(plan, "already exists: what is ignored is left as it is (content)")
	l.apply(plan)
	l.wantFile("a", "there\n")
	l.want(nil, l.file("a", "a", "one\n", ignoring("[content]")))
	// It is found again under another name.
	l.apply(l.want([]string{"file.other: rename"}, l.file("other", "a", "two\n", ignoring("[content]"))))
	l.wantFile("a", "there\n")
}

func TestIgnoredArgumentOfAReplacedObject(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", ignoring("all"))))
	l.overwrite("by hand\n")
	// What identifies the object is never ignored, and the new one is as declared.
	plan := l.want([]string{"file.a: replace"}, l.file("a", "b", "two\n", ignoring("all")))
	l.wantShown(plan, l.path("a")+" on me will be deleted", "drift: changed outside of tofa", "+two")
	l.apply(plan)
	l.wantNoFile("a")
	l.wantFile("b", "two\n")

	l.overwrite("there\n")
	plan = l.want([]string{"file.a: replace"}, l.file("a", "a", "three\n", ignoring("[content]")))
	l.wantNotShown(plan, "overwritten", "there", "three")
	l.apply(plan)
	l.wantNoFile("b")
	l.wantFile("a", "there\n")
}

func TestIgnoreAll(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", ignoring("all"))))
	l.overwrite("by hand\n")
	l.check(os.Chmod(l.path("a"), 0o640))
	l.want(nil, l.file("a", "a", "two\n", "mode = \"0600\"\n  validate = \"true %s\"\n  "+ignoring("all")))
	l.wantShown(l.want([]string{"file.a: update"}, l.file("a", "a", "one\n", "")), "drift", "mode: 0640 -> 0644")
}

func TestIgnoredOption(t *testing.T) {
	l := newLab(t)
	file := func(content, validate, more string) string {
		return l.file("a", "a", content, "validate = \""+validate+"\"\n  "+more)
	}
	l.apply(l.want([]string{"file.a: create"}, file("one\n", "true %s", "")))
	l.want(nil, file("one\n", "false %s", ignoring("[validate]")))
	// The last one is still used, and stays in the state.
	l.apply(l.want([]string{"file.a: update"}, file("two\n", "false %s", ignoring("[validate]"))))
	l.wantShown(l.want([]string{"file.a: refresh"}, file("two\n", "false %s", "")), "validate: false %s")
}

func TestIgnoredSecretStaysHidden(t *testing.T) {
	l := newLab(t)
	const password = "variable \"password\" {\n  default = \"hunter2\"\n  sensitive = true\n}\n"
	l.apply(l.want([]string{"file.a: create"}, password, strings.Replace(l.file("a", "a", "X", ""), `"X"`, "var.password", 1)))
	// The secret is still on the machine.
	l.apply(l.want([]string{"file.a: update"}, l.file("a", "a", "public", `mode = "0640"`+"\n  "+ignoring("[content]"))))
	l.wantFile("a", "hunter2")
	plan := l.want([]string{"file.a: update"}, l.file("a", "a", "public", ""))
	l.wantShown(plan, "is sensitive")
	l.wantNotShown(plan, "hunter2", "sha256")
}

func TestIgnoredContentThatComesDuringTheApply(t *testing.T) {
	s := newServer(t)
	conf := func(more string) string {
		return strings.Replace(s.conf(), "content", more+"\n  "+ignoring("[content]")+"\n  content", 1)
	}
	read := func() string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(s.dir, "conf"))
		s.check(err)
		return string(content)
	}
	// The plan tells that the file is made: it is, although the package brings one.
	s.apply(s.want([]string{"package.web: create", "file.conf: create"}, webPackage, conf("")))
	if got := read(); got != "mine\n" {
		t.Errorf("got %q, want what is declared", got)
	}
	s.put("conf", "by hand\n")
	s.check(os.Remove(filepath.Join(s.dir, "version")))
	// The package comes back with its own file, which exists: it stays.
	s.apply(s.want([]string{"package.web: create"}, webPackage, conf("")))
	if got := read(); got != "default\n" {
		t.Errorf("got %q, want what is on the machine", got)
	}
	s.want(nil, webPackage, conf(""))
	s.check(os.Remove(filepath.Join(s.dir, "version")))
	s.apply(s.want([]string{"package.web: create", "file.conf: update"}, webPackage, conf(`mode = "0600"`)))
	if got := read(); got != "default\n" {
		t.Errorf("got %q, want what is on the machine", got)
	}
}

func TestIgnoredVersion(t *testing.T) {
	s := newServer(t)
	pinned := func(version, more string) string {
		return strings.Replace(webPackage, "}", "  version = \""+version+"\"\n  "+more+"\n}", 1)
	}
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	ignored := pinned("2.0", ignoring("[version]"))
	s.want(nil, ignored)
	// The version of what came with it, and the files, change with the version.
	s.put("version", "1.1\n")
	s.put("lib", "1.1\n")
	s.put("program", "new\n")
	s.want(nil, ignored)
	s.apply(s.want([]string{"file.b: create"}, ignored, s.file("b", "b", "", "")))

	// Neither a file nor a removal is hidden.
	s.put("program", "altered\n")
	s.wantShown(s.want([]string{"package.web: refresh"}, ignored, s.file("b", "b", "", "")), "drift", "/program")
	s.put("program", "new\n")
	s.check(os.Remove(filepath.Join(s.dir, "lib")))
	plan := s.want([]string{"package.web: refresh"}, ignored, s.file("b", "b", "", ""))
	s.wantShown(plan, "lib, that came with it: 1.1 -> (none)")
	s.want([]string{"package.web: delete", "file.b: delete"})

	s.put("lib", "1.1\n")
	s.wantShown(s.want([]string{"package.web: update"}, pinned("2.0", ""), s.file("b", "b", "", "")), "version: 1.1 -> 2.0")
}

func TestIgnoredArgumentAndRollback(t *testing.T) {
	l := newFar(t)
	const kept = "rollback = 60\nlifecycle { ignore_changes = [content] }\n"
	l.apply(l.within(20, l.conf("one", kept)))
	l.check(os.WriteFile(filepath.Join(l.root, "conf"), []byte("by hand"), 0o644))
	l.cut = true
	if err := l.try(l.within(1, l.conf("two", "mode = \"0600\"\n"+kept))); err == nil || !strings.Contains(err.Error(), "undone") {
		t.Errorf("got %v, want the change to be undone", err)
	}
	l.cut = false
	l.apply(l.within(20, l.conf("two", "mode = \"0600\"\n"+kept)))
	l.wantConf("by hand")
}

func TestIgnoredArgumentsOfInstancesAndModules(t *testing.T) {
	l := newLab(t)
	files := "resource \"file\" \"a\" {\n  for_each = toset([\"a\", \"b\"])\n  host = %s\n  path = \"" + l.files + "/${each.key}\"\n  content = %q\n  lifecycle { ignore_changes = [content] }\n}\n"
	replace := func(host, content string) string {
		return strings.NewReplacer("%s", host, "%q", `"`+content+`"`).Replace(files)
	}
	l.apply(l.want([]string{`file.a["a"]: create`, `file.a["b"]: create`}, replace("host.me", "one")))
	l.want(nil, replace("host.me", "two"))

	l.check(os.Mkdir(filepath.Join(l.configuration, "web"), 0o700))
	module := "variable \"host\" { type = host }\nvariable \"content\" {}\n" + strings.Replace(replace("var.host", "X"), `"X"`, "var.content", 1)
	l.check(os.WriteFile(filepath.Join(l.configuration, "web", "main.hcl"), []byte(module), 0o600))
	call := func(content string) string {
		return "module \"web\" {\n  source = \"./web\"\n  host = host.me\n  content = \"" + content + "\"\n}\n"
	}
	l.apply(l.want([]string{`module.web.file.a["a"]: rename`, `module.web.file.a["b"]: rename`}, call("three")))
	l.wantFile("a", "one")
	l.want(nil, call("four"))
	plan, diags := Destroy(l.load(call("four")), l.store, transport.Connector{}.Connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	t.Cleanup(func() { l.check(plan.Close()) })
	l.wantShown(plan, "Plan: 2 to delete.")
	l.apply(plan)
	l.wantNoFile("a")
}

func TestIgnoredUnknownValue(t *testing.T) {
	o := newObjects(t)
	file := func(more string) string {
		return strings.Replace(o.secret("test_thing.a.id"), "content", more+"\n  "+ignoring("[content]")+"\n  content", 1)
	}
	o.apply(o.expect([]string{"test_thing.a: create", "file.s: create"}, thing("a", `name = "a"`), file("")))
	o.content("id of a")
	// The object is made again: its ID is not known, and nothing waits for it.
	plan := o.expect([]string{"test_thing.a: replace"}, thing("a", `name = "b"`), file(""))
	o.apply(plan)
	o.content("id of a")
	plan = o.expect([]string{"test_thing.a: replace", "file.s: update"}, thing("a", `name = "c"`), file(`mode = "0600"`))
	o.shows(plan, "mode: 0644 -> 0600")
	o.wantNotShown(plan, "content", "overwritten")
	o.check(os.WriteFile(o.path("s"), []byte("id by hand"), 0o644))
	o.apply(plan)
	o.content("id by hand")
	// Another value that is not known still is one.
	plan = o.expect([]string{"test_thing.a: replace", "file.s: update"}, thing("a", `name = "d"`), file(`mode = test_thing.a.id == "id of d" ? "0640" : "0600"`))
	if text := o.shows(plan, "mode: (known after apply)"); strings.Contains(text, "content") {
		t.Errorf("got the ignored argument in:\n%s", text)
	}
	o.apply(plan)
	o.content("id by hand")
	o.wantMode("s", 0o640)
	// The object that is gone is made with the declared value.
	o.check(os.Remove(o.path("s")))
	o.apply(o.expect([]string{"test_thing.a: replace", "file.s: create"}, thing("a", `name = "e"`), file("")))
	o.content("id of e")
}

// once declares a command, that is not a drift, to run before others.
func (l *lab) once(command string) string {
	return "resource \"command\" \"once\" {\n  host = host.me\n  creates = \"" + l.path("done") + "\"\n  create = \"touch " + l.path("done") + "; " + command + "\"\n}\n"
}

func TestIgnoredUnknownValueOfAnObjectThatComes(t *testing.T) {
	o := newObjects(t)
	file := strings.Replace(o.secret("test_thing.a.id"), "content", "depends_on = [command.once]\n  "+ignoring("[content]")+"\n  content", 1)
	o.apply(o.expect([]string{"command.once: create", "test_thing.a: create", "file.s: create"}, o.once("echo other >"+o.path("s")), thing("a", `name = "a"`), file))
	o.content("id of a")
}

func TestIgnoredArgumentOfAnObjectThatGoes(t *testing.T) {
	l := newLab(t)
	declared := func(content string) string {
		return l.file("a", "a", content, "depends_on = [command.once]\n  "+ignoring("[content]"))
	}
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", "")))
	l.apply(l.want([]string{"command.once: create"}, l.once("rm "+l.path("a")), declared("two\n")))
	l.wantFile("a", "two\n")
}

// busy is a machine where another program changes a file each time that it is
// written.
type busy struct {
	transport.Machine
	path string
}

func (b busy) Do(request agent.Request) (*resource.Object, error) {
	object, err := b.Machine.Do(request)
	if err == nil && request.Operation == agent.Write {
		err = os.WriteFile(b.path, []byte("busy"), 0o600)
	}
	return object, err
}

func TestIgnoredContentThatChangesAtOnce(t *testing.T) {
	l := newFar(t)
	const kept = "lifecycle { ignore_changes = [content] }\n"
	l.apply(l.within(0, l.conf("one", kept)))
	l.wrap = func(machine transport.Machine) transport.Machine {
		return busy{machine, filepath.Join(l.root, "conf")}
	}
	l.apply(l.within(0, l.conf("one", "mode = \"0600\"\n"+kept)))
	l.wantConf("busy")
}

func TestIgnoredOptionOfAnUnansweredCommand(t *testing.T) {
	l := newLab(t)
	command := func(create, more string) string {
		return "resource \"command\" \"q\" {\n  host = host.me\n  unless = \"test -e " + l.path("a") + " || exit 75\"\n  create = \"" + create + "\"\n  depends_on = [file.a]\n  " + more + "\n}\n"
	}
	gate := l.file("a", "a", "", "")
	l.apply(l.want([]string{"file.a: create", "command.q: create"}, gate, command("one", "")))
	l.check(os.Remove(l.path("a")))
	l.apply(l.want([]string{"file.a: create"}, gate, command("two", ignoring("[create]"))))
	l.wantShown(l.want([]string{"command.q: refresh"}, gate, command("two", "")), "create: two")
}

func TestIgnoredDriftIsNotShownWithAnother(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", ignoring("[mode]"))))
	l.overwrite("two\n")
	l.check(os.Chmod(l.path("a"), 0o640))
	plan := l.want([]string{"file.a: update"}, l.file("a", "a", "one\n", ignoring("[mode]")))
	l.wantShown(plan, "drift", "-two")
	l.wantNotShown(plan, "mode")

	change := &Change{
		Recorded:  &state.Resource{Attributes: map[string]string{"version": "1"}, Brought: map[string]string{"changed": "1", "gone": "1"}},
		Actual:    &resource.Object{Attributes: map[string]string{"version": "2"}, Brought: map[string]string{"changed": "2"}},
		keptDrift: resource.Keep(resource.Package{}, []string{"version"}),
	}
	var text strings.Builder
	change.showDrift(&text)
	if want := "  drift: changed outside of tofa\n    gone, that came with it: 1 -> (none)\n"; text.String() != want {
		t.Errorf("got %q, want %q", text.String(), want)
	}
}

func TestIgnoredArgumentInASavedPlan(t *testing.T) {
	l := newLab(t)
	declared := l.file("a", "a", "two\n", `mode = "0600"`+"\n  "+ignoring("[content]"))
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", ignoring("[content]"))))
	saved, err := l.want([]string{"file.a: update"}, declared).Save(l.configuration, "", nil)
	l.check(err)
	for _, hidden := range []string{"two", "content"} {
		if strings.Contains(saved.Text, hidden) {
			t.Errorf("got %q in:\n%s", hidden, saved.Text)
		}
	}
	l.overwrite("by hand\n")
	l.check(saved.Check(l.want([]string{"file.a: update"}, declared)))
	if err := saved.Check(l.want([]string{"file.a: update"}, l.file("a", "a", "two\n", `mode = "0600"`))); err == nil {
		t.Error("a plan that ignores nothing is taken for the saved one")
	}
	l.check(os.Chmod(l.path("a"), 0o640))
	if err := saved.Check(l.want([]string{"file.a: update"}, declared)); err == nil {
		t.Error("a change of what is not ignored is not noticed")
	}
}

func TestIgnoreChangesErrors(t *testing.T) {
	l := newLab(t)
	ignored := func(kind, arguments, list string) string {
		return "resource \"" + kind + "\" \"a\" {\n  host = host.me\n  " + arguments + "\n  " + ignoring(list) + "\n}\n"
	}
	const file = "path = \"/a\"\n  content = \"\""
	for text, want := range map[string]string{
		ignored("file", file, "[colour]"):                                            "no argument \"colour\" that can be ignored. The arguments are: content, group, mode, owner, validate.",
		ignored("file", file, "[host]"):                                              "no argument \"host\"",
		ignored("file", file, "[all]"):                                               "write ignore_changes = all, without brackets",
		ignored("file", file, "[mode, path]"):                                        "\"path\" tells which object is managed",
		ignored("file", file, "[content[0]]"):                                        "can only be ignored as a whole",
		ignored("command", "creates = \"/a\"\n  create = \"true\"", "[creates]"):     "\"creates\" tells which object",
		ignored("authorized_key", "user = \"a\"\n  key = \"ssh-rsa AAAA\"", "[key]"): "\"key\" tells which object",
	} {
		if diags := Check(l.load(text)); !strings.Contains(diags.Error(), want) {
			t.Errorf("got %v, want %q", diags, want)
		}
	}
	for _, text := range []string{ignored("file", file, "[]"), ignored("file", file, "all"), ignored("hostname", "name = \"a\"", "[name]")} {
		if diags := Check(l.load(text)); diags.HasErrors() {
			t.Errorf("%s: got %v", text, diags)
		}
	}
}
