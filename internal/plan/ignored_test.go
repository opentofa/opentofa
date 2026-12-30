// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider/providertest"
)

// outside changes the text of an object without tofa.
func (o *objects) outside(name, from, to string) {
	o.Helper()
	path := providertest.Path(o.dir, name)
	text, err := os.ReadFile(path)
	o.check(err)
	if !strings.Contains(string(text), from) {
		o.Fatalf("no %s in %s", from, text)
	}
	o.check(os.WriteFile(path, []byte(strings.Replace(string(text), from, to, 1)), 0o600))
}

func (o *objects) has(name, want string) {
	o.Helper()
	text, err := os.ReadFile(providertest.Path(o.dir, name))
	o.check(err)
	if !strings.Contains(string(text), want) {
		o.Errorf("got %s, want %s in it", text, want)
	}
}

func sized(name, size, more string) string {
	return thing("a", "name = \""+name+"\"\nsize = "+size+"\n"+more)
}

func TestIgnoredAttributeOfAnObject(t *testing.T) {
	o := newObjects(t)
	size := ignoring("[size]")
	action := "action \"command\" \"note\" {\n  host = host.me\n  command = \"echo ran >> " + o.path("log") + "\"\n  triggered_by = [test_thing.a]\n}"
	o.apply(o.expect([]string{"test_thing.a: create", "file.s: create", "action.command.note: run"}, sized("a", "1", size), o.secret("tostring(test_thing.a.size)"), action))
	o.wantRuns(1)
	o.expect(nil, sized("a", "2", size), o.secret("tostring(test_thing.a.size)"), action)
	o.wantRuns(1)

	// What uses it has the value of the object.
	o.outside("a", `"size":1`, `"size":7`)
	plan := o.expect([]string{"file.s: update"}, sized("a", "2", size), o.secret("tostring(test_thing.a.size)"), action)
	o.wantNotShown(plan, "test_thing.a")
	o.apply(plan)
	o.content("7")
	if text := string(o.saved()["test_thing.a"].Value); !strings.Contains(text, `"size":7`) {
		t.Errorf("got %s in the state, want what was found", text)
	}

	// Another change keeps it, and is told alone.
	o.outside("a", `"size":7`, `"size":8`)
	plan = o.expect([]string{"test_thing.a: update", "file.s: update", "action.command.note: run"}, sized("a", "2", "rule { port = 80 }\n"+size), o.secret("tostring(test_thing.a.size)"), action)
	o.wantNotShown(plan, "size", "drift")
	o.apply(plan)
	o.has("a", `"size":8`)
	o.has("a", `"port":80`)
	o.content("8")

	plan = o.expect([]string{"test_thing.a: update", "file.s: update", "action.command.note: run"}, sized("a", "2", "rule { port = 80 }"), o.secret("tostring(test_thing.a.size)"), action)
	o.shows(plan, "size: 8 -> 2")
	o.wantNotShown(plan, "drift")

	// Another object has the declared value.
	o.outside("a", `"size":8`, `"size":9`)
	plan = o.expect([]string{"test_thing.a: replace", "file.s: update", "action.command.note: run"}, sized("b", "3", size), o.secret("tostring(test_thing.a.size)"), action)
	o.shows(plan, "for the change of: name", "drift: changed outside of tofa\n    size: 8 -> 9", "size: 9 -> 3")
	o.apply(plan)
	o.has("b", `"size":3`)

	o.check(os.Remove(providertest.Path(o.dir, "b")))
	o.apply(o.expect([]string{"test_thing.a: create", "action.command.note: run"}, sized("b", "3", size), o.secret("tostring(test_thing.a.size)"), action))
	o.has("b", `"size":3`)
	o.outside("b", `"size":3`, `"size":4`)
	o.shows(o.expect([]string{"file.s: delete", "test_thing.a: delete"}), "drift: changed outside of tofa", "size: 3 -> 4")
}

func TestIgnoredNameOfAnObject(t *testing.T) {
	o := newObjects(t)
	o.apply(o.expect([]string{"test_thing.a: create"}, sized("a", "1", "")))
	// The provider would make another object for it.
	o.expect(nil, sized("b", "1", ignoring("[name]")))
	o.expect(nil, sized("b", "2", ignoring("all")))
	o.expect([]string{"test_thing.a: update"}, sized("b", "2", ignoring("[name]")))
	o.expect([]string{"test_thing.a: replace"}, sized("b", "2", ""))
}

func TestIgnoredPartOfABlock(t *testing.T) {
	o := newObjects(t)
	rules := func(one, two string) string {
		return thing("a", "name = \"a\"\nrule {\n port = "+one+"\n label = \"one\"\n}\nrule { port = "+two+" }\n"+ignoring("[rule[0].port]"))
	}
	o.apply(o.expect([]string{"test_thing.a: create"}, rules("80", "443")))
	o.expect(nil, rules("81", "443"))
	o.apply(o.expect([]string{"test_thing.a: update"}, rules("81", "444")))
	o.has("a", `"port":80`)
	o.has("a", `"port":444`)
}

func TestObjectThatWasNotFinished(t *testing.T) {
	o := newObjects(t)
	if err := o.try(o.expect([]string{"test_thing.a: create"}, sized("half", "1", ignoring("all")))); err == nil {
		t.Fatal("got no error, want a failure")
	}
	o.shows(o.expect([]string{"test_thing.a: replace"}, sized("half", "2", ignoring("all"))), "its creation failed", "size: 1 -> 2")
}

func TestIgnoredSecretOfAnObject(t *testing.T) {
	o := newObjects(t)
	const secret = "variable \"size\" {\n  default = 4242\n  sensitive = true\n}"
	o.apply(o.expect([]string{"test_thing.a: create"}, secret, sized("a", "var.size", "")))
	// It is still the secret, whatever is declared.
	blocks := []string{sized("a", "1", ignoring("[size]")), o.secret("tostring(test_thing.a.size)")}
	plan := o.expect([]string{"file.s: create"}, blocks...)
	o.shows(plan, "it is sensitive")
	o.wantNotShown(plan, "4242")
	o.apply(plan)
	o.content("4242")
	o.expect(nil, blocks...)
	if got := o.saved()["test_thing.a"].Sensitive; !slices.Contains(got, "size") {
		t.Errorf("got %v, want the size to be sensitive in the state", got)
	}
	o.outside("a", "4242", "4343")
	plan = o.expect([]string{"test_thing.a: update", "file.s: update"}, sized("a", "1", "rule { port = 80 }\n"+ignoring("[size]")), blocks[1])
	o.wantNotShown(plan, "4242", "4343")
	described, err := plan.describe(time.Time{})
	o.check(err)
	if text := o.withoutFolder(string(described)); strings.Contains(text, "4343") || strings.Contains(text, `"drifted":true`) {
		t.Errorf("got the secret or a drift in %s", described)
	}
	// It is hidden each time that the configuration is evaluated.
	hidden := func() {
		t.Helper()
		current, err := plan.evaluate()
		o.check(err)
		if !config.IsSensitive(current.Resources["test_thing.a"].Value.GetAttr("size")) {
			t.Error("the kept value is no longer sensitive")
		}
	}
	hidden()
	o.apply(plan)
	hidden()
	o.wantNotShown(o.expect([]string{"test_thing.a: update", "file.s: update"}, sized("a", "1", ""), blocks[1]), "4343")

	// Neither the state alone nor an action gives it away.
	action := "action \"command\" \"note\" {\n  host = host.me\n  command = \"echo ${test_thing.a.size}\"\n}"
	_, diags := o.planned(RunAction("action.command.note"), true, blocks[0], action)
	wantDetail(t, diags, "cannot use a sensitive value")

	// Another object has the declared size, which is not one.
	plan = o.expect([]string{"test_thing.a: replace", "file.s: update"}, sized("b", "1", ignoring("[size]")), blocks[1])
	if secret := plan.engine.lookup("test_thing.a").secret; len(secret) > 0 {
		t.Errorf("got %v, want no secret in the new object", secret)
	}
	o.apply(plan)
	if got := o.saved()["test_thing.a"].Sensitive; slices.Contains(got, "size") {
		t.Errorf("got %v, want the size not to be sensitive", got)
	}
}

func TestIgnoredUnknownValueOfAnObject(t *testing.T) {
	o := newObjects(t)
	blocks := func(name, more string) []string {
		return []string{thing("a", "name = \""+name+"\""), thing("b", "name = \"b\"\nsize = test_thing.a.id == \"id of longer\" ? 12 : 7\n"+more+ignoring("[size]"))}
	}
	o.apply(o.expect([]string{"test_thing.a: create", "test_thing.b: create"}, blocks("a", "")...))
	o.has("b", `"size":7`)
	o.apply(o.expect([]string{"test_thing.a: replace"}, blocks("longer", "")...))
	plan := o.expect([]string{"test_thing.a: replace", "test_thing.b: update"}, blocks("a", "rule { port = 80 }\n")...)
	o.wantNotShown(plan, "size")
	o.apply(plan)
	o.has("b", `"size":7`)
	o.check(os.Remove(providertest.Path(o.dir, "b")))
	o.apply(o.expect([]string{"test_thing.a: replace", "test_thing.b: create"}, blocks("longer", "")...))
	o.has("b", `"size":12`)
}

func TestIgnoredAttributeOfALegacyProvider(t *testing.T) {
	o := newObjects(t)
	o.apply(o.expect([]string{"test_thing.a: create"}, sized(providertest.Legacy, "1", ignoring("[size]"))))
	o.has(providertest.Legacy, `"size":1001`)
	o.expect(nil, sized(providertest.Legacy, "2", ignoring("[size]")))
}

func TestIgnoredAttributeOfAnImportedObject(t *testing.T) {
	o := newObjects(t)
	o.apply(o.expect([]string{"test_thing.a: create"}, sized("a", "5", "")))
	o.check(os.Remove(filepath.Join(o.configuration, "main.hcl")))
	saved, err := o.store.Read()
	o.check(err)
	delete(saved.Objects, "test_thing.a")
	o.check(o.store.Write(saved))
	o.imported("test_thing.a", "a", sized("a", "1", ignoring("[size]")))
	o.expect(nil, sized("a", "1", ignoring("[size]")))
}

func TestIgnoredAttributeOfInstancesAndModules(t *testing.T) {
	o := newObjects(t)
	things := func(size string) string {
		return "resource \"test_thing\" \"a\" {\n  for_each = toset([\"x\", \"y\"])\n  name = each.key\n  size = " + size + "\n  " + ignoring("[size]") + "\n}\n"
	}
	o.apply(o.expect([]string{`test_thing.a["x"]: create`, `test_thing.a["y"]: create`}, things("1")))
	o.expect(nil, things("2"))
	o.check(os.Mkdir(filepath.Join(o.configuration, "inner"), 0o700))
	o.check(os.WriteFile(filepath.Join(o.configuration, "inner", "main.hcl"), []byte("providers {\n  test = { source = \"../terraform-provider-test\" }\n}\nvariable \"size\" {}\n"+strings.ReplaceAll(strings.ReplaceAll(things("var.size"), `"x"`, `"m"`), `"y"`, `"n"`)), 0o600))
	call := func(size string) string {
		return "module \"in\" {\n  source = \"./inner\"\n  size = " + size + "\n}"
	}
	o.apply(o.expect([]string{`module.in.test_thing.a["m"]: create`, `module.in.test_thing.a["n"]: create`}, things("2"), call("1")))
	o.expect(nil, things("2"), call("2"))
	plan, diags := o.planned(Destroy, true, things("2"), call("2"))
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	o.apply(plan)
	if left, err := os.ReadDir(o.dir); err != nil || len(left) > 0 {
		t.Errorf("still there: %v (%v)", left, err)
	}
}

func TestIgnoredAttributeInASavedPlan(t *testing.T) {
	o := newObjects(t)
	o.apply(o.expect([]string{"test_thing.a: create"}, sized("a", "1", ignoring("[size]"))))
	declared := sized("a", "2", "rule { port = 80 }\n"+ignoring("[size]"))
	saved, err := o.expect([]string{"test_thing.a: update"}, declared).Save(o.configuration, "", nil)
	o.check(err)
	o.outside("a", `"size":1`, `"size":7`)
	plan := o.expect([]string{"test_thing.a: update"}, declared)
	o.check(saved.Check(plan))
	o.apply(plan)
	o.has("a", `"size":7`)
	o.outside("a", `"port":80`, `"port":81`)
	if err := saved.Check(o.expect([]string{"test_thing.a: update"}, declared)); err == nil {
		t.Error("a change of what is not ignored is not noticed")
	}
}
