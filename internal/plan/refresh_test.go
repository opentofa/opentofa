// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

// refreshes plans to record what is there, checks the changes and records them.
func (o *objects) refreshes(want []string, blocks ...string) *Plan {
	o.Helper()
	plan, diags := o.planned(Options{RefreshOnly: true}.Plan, true, blocks...)
	if diags.HasErrors() {
		o.Fatal(diags)
	}
	o.same(plan, want)
	return plan
}

func TestRefresh(t *testing.T) {
	o := newObjects(t)
	blocks := []string{
		o.file("a", "a", "one\n", ""), o.file("gone", "gone", "x", ""), o.file("same", "same", "x", ""),
		thing("a", "name = \"a\"\nsize = 8"), thing("gone", "name = \"gone\""), thing("same", "name = \"same\""),
	}
	o.apply(o.expect([]string{"file.a: create", "file.gone: create", "file.same: create", "test_thing.a: create", "test_thing.gone: create", "test_thing.same: create"}, blocks...))
	before, err := o.store.Read()
	o.check(err)
	o.refreshes(nil, blocks...)

	o.check(os.WriteFile(o.path("a"), []byte("two\n"), 0o600))
	o.check(os.Chmod(o.path("a"), 0o640))
	o.check(os.Remove(o.path("gone")))
	o.check(os.Remove(providertest.Path(o.dir, "gone")))
	o.outside("a", `"size":8`, `"size":9`)
	want := []string{"file.a: refresh", "file.gone: forget", "test_thing.a: refresh", "test_thing.gone: forget"}
	plan := o.refreshes(want, blocks...)
	o.shows(plan, "file.a on me: refresh\n  drift: changed outside of tofa\n", "-one\n", "+two\n", "file.gone on me: forget\n  drift: deleted outside of tofa", "size: 8 -> 9", "test_thing.gone: forget\n  drift: deleted outside of tofa", "Plan: 2 to refresh, 2 to forget.")

	// The declaration has no part in it.
	o.apply(o.refreshes(want, "host \"other\" { connection = \"local\" }"))
	o.wantFile("a", "two\n")
	o.wantNoFile("gone")
	after, err := o.store.Read()
	o.check(err)
	one := after.Resources["file.a"]
	if one.Attributes["mode"] != "0640" || len(one.Versions) != 2 || after.Resources["file.gone"] != nil || after.Objects["test_thing.gone"] != nil || !strings.Contains(string(after.Objects["test_thing.a"].Value), `"size":9`) {
		t.Errorf("got %+v and %s, want what was found", one, after.Objects["test_thing.a"].Value)
	}
	if one.Versions[0].SHA256 == before.Resources["file.a"].Versions[0].SHA256 || one.Versions[1].SHA256 != before.Resources["file.a"].Versions[0].SHA256 {
		t.Errorf("got the versions %+v, want the one that was found before the one applied", one.Versions)
	}
	// What was not applied may be a secret of someone else.
	if _, err := o.store.Content(one.Versions[0].SHA256); err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("got %v, want no copy of the content that was found", err)
	}
	o.refreshes(nil, blocks...)

	// The next plan goes back to what is declared, without any drift.
	plan = o.expect([]string{"file.a: update", "file.gone: create", "test_thing.a: update", "test_thing.gone: create"}, blocks...)
	if text := o.shows(plan, "size: 9 -> 8"); strings.Contains(text, "drift") {
		t.Errorf("got %s, want no drift", text)
	}
	o.apply(plan)
	o.wantFile("a", "one\n")
	o.expect(nil, blocks...)
}

func TestRefreshOfASavedPlan(t *testing.T) {
	o := newObjects(t)
	a := o.file("a", "a", "one", "")
	o.apply(o.expect([]string{"file.a: create"}, a))
	o.check(os.WriteFile(o.path("a"), []byte("two"), 0o600))
	saved, err := o.refreshes([]string{"file.a: refresh"}, a).Save(o.configuration, "", nil)
	o.check(err)
	if !reflect.DeepEqual(saved.Options, Options{RefreshOnly: true}) {
		t.Errorf("got the options %+v", saved.Options)
	}
	o.check(saved.Check(o.refreshes([]string{"file.a: refresh"}, a)))
	o.check(os.WriteFile(o.path("a"), []byte("three"), 0o600))
	if err := saved.Check(o.refreshes([]string{"file.a: refresh"}, a)); err == nil {
		t.Error("got no error, want the plan refused as something else is there")
	}
}

// TestRefreshKeepsWhatIsMarked checks that only what was found changes.
func TestRefreshKeepsWhatIsMarked(t *testing.T) {
	o := newObjects(t)
	blocks := []string{o.file("a", "a", "one", ""), thing("a", "name = \"a\"\nsize = 8")}
	o.apply(o.expect([]string{"file.a: create", "test_thing.a: create"}, blocks...))
	unlock, err := o.store.Lock()
	o.check(err)
	saved, err := o.store.Read()
	o.check(err)
	saved.Resources["file.a"].Tainted, saved.Objects["test_thing.a"].Unfinished = true, true
	o.check(o.store.Write(saved))
	o.check(unlock())
	o.check(os.WriteFile(o.path("a"), []byte("two"), 0o600))
	o.outside("a", `"size":8`, `"size":9`)
	o.apply(o.refreshes([]string{"file.a: refresh", "test_thing.a: refresh"}, blocks...))
	saved, err = o.store.Read()
	o.check(err)
	if !saved.Resources["file.a"].Tainted || !saved.Objects["test_thing.a"].Unfinished {
		t.Errorf("got %+v and %+v, want them still to replace", saved.Resources["file.a"], saved.Objects["test_thing.a"])
	}
}
