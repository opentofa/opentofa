// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	purgedWeb = strings.Replace(webPackage, "name = \"web\"", "name = \"web\"\n  purge_on_delete = true", 1)
	purgedApp = strings.Replace(appPackage, "name = \"app\"", "name = \"app\"\n  purge_on_delete = true", 1)
)

const purgeText = "purge: the configuration files are deleted for good"

// extra is a file that a purge of web deletes. Nothing tells that it needs the
// package.
func (s server) extra() string {
	return "resource \"file\" \"extra\" {\n  host = host.me\n  path = \"" + s.dir + "/extra\"\n  content = \"mine\\n\"\n}\n"
}

// wantPurged checks which packages were purged, in order.
func (s server) wantPurged(names ...string) {
	s.Helper()
	log, err := os.ReadFile(filepath.Join(s.dir, "purged"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.Fatal(err)
	}
	if got, want := strings.Join(strings.Fields(string(log)), " "), strings.Join(names, " "); got != want {
		s.Errorf("got %q purged, want %q", got, want)
	}
}

func (s server) wantNotShown(plan *Plan, text string) {
	s.Helper()
	var shown strings.Builder
	s.check(plan.Show(&shown))
	if strings.Contains(shown.String(), text) {
		s.Errorf("got %q in:\n%s", text, shown.String())
	}
}

func TestPurgeWithWhatCameWithThePackage(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, purgedWeb))
	s.want(nil, purgedWeb)
	plan := s.want([]string{"package.web: delete"})
	s.wantShown(plan, "web will be purged", "unless something else needs it: lib", purgeText)
	s.apply(plan)
	s.wantPurged("web", "lib")
	s.wantInstalled("conf", false)
}

func TestNoPurgeUnlessAsked(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	plan := s.want([]string{"package.web: delete"})
	s.wantShown(plan, "web will be deleted")
	s.wantNotShown(plan, "purge")
	s.apply(plan)
	s.wantPurged()
	s.wantInstalled("conf", true)
}

func TestPurgeIsOnlyRecorded(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	plan := s.want([]string{"package.web: refresh"}, purgedWeb)
	s.wantShown(plan, "purge_on_delete: true", "only the state changes now")
	s.wantNotShown(plan, purgeText)
	s.apply(plan)
	s.want(nil, purgedWeb)
	plan = s.want([]string{"package.web: refresh"}, webPackage)
	s.wantShown(plan, "purge_on_delete: no longer set")
	s.apply(plan)
	s.wantPurged()
	s.wantInstalled("version", true)
}

func TestNoPurgeForAnotherVersion(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, purgedWeb))
	s.put("version", "0.9\n")
	plan := s.want([]string{"package.web: update"}, strings.Replace(purgedWeb, "purge_on_delete", "version = \"1.0\"\n  purge_on_delete", 1))
	s.wantNotShown(plan, purgeText)
	if plan.Changes[0].purges() {
		t.Error("another version purges the package")
	}
}

func TestNoPurgeOfAReplacedPackage(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, purgedWeb))
	other := strings.Replace(purgedWeb, "name = \"web\"", "name = \"app\"", 1)
	plan := s.want([]string{"package.web: replace"}, other)
	s.wantShown(plan, "not purged, as another package replaces it")
	s.wantNotShown(plan, purgeText)
	s.apply(plan)
	s.wantPurged()
	s.wantInstalled("version", false)
	s.wantInstalled("conf", true)
	// The new one took charge of lib, and is purged with it.
	s.apply(s.want([]string{"package.web: delete"}))
	s.wantPurged("app", "lib")
}

// The former package is removed once the new one is there, which may use its files.
func TestNoPurgeOnceTheNewPackageIsMade(t *testing.T) {
	s := newServer(t)
	first := strings.Replace(purgedWeb, "purge_on_delete = true", "purge_on_delete = true\n  lifecycle {\n    create_before_destroy = true\n  }", 1)
	s.apply(s.want([]string{"package.web: create"}, first))
	plan := s.want([]string{"package.web: replace", "package.web (former object): delete"}, strings.Replace(first, "name = \"web\"", "name = \"app\"", 1))
	s.wantShown(plan, "not purged, as another package replaces it")
	s.wantNotShown(plan, purgeText)
	s.apply(plan)
	s.wantPurged()
	s.wantInstalled("version", false)
	s.wantInstalled("app", true)
	s.wantInstalled("conf", true)
}

func TestPurgeLeavesWhatAnotherPackageNeeds(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, purgedWeb))
	s.apply(s.want([]string{"package.app: create"}, purgedWeb, appPackage))
	s.apply(s.want([]string{"package.web: delete"}, appPackage))
	s.wantPurged("web")
	s.wantInstalled("lib", true)
	// It now goes as the one that took charge of it does.
	s.apply(s.want([]string{"package.app: delete"}))
	s.wantPurged("web")
	s.wantInstalled("lib", false)
}

func TestAdoptedPackageIsNotPurged(t *testing.T) {
	s := newServer(t)
	s.put("app", "1.0\n")
	s.apply(s.want([]string{"package.app: adopt"}, purgedApp))
	plan := s.want([]string{"package.app: forget"})
	s.wantNotShown(plan, "purge")
	s.apply(plan)
	s.wantPurged()
	s.wantInstalled("app", true)
}

func TestPurgeOfAPackageRemovedOutside(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, purgedWeb))
	s.check(os.Remove(filepath.Join(s.dir, "version")))
	plan := s.want([]string{"package.web: forget"})
	s.wantShown(plan, "no longer installed: nothing is purged")
	s.apply(plan)
	s.wantPurged()
	s.wantInstalled("conf", true)
}

func TestPurgeOfADeclaredFile(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, purgedWeb))
	s.apply(s.want([]string{"file.extra: create"}, purgedWeb, s.extra()))
	s.apply(s.want([]string{"package.web: delete"}, s.extra()))
	s.wantInstalled("extra", false)
	// The next apply makes it again.
	s.apply(s.want([]string{"file.extra: create"}, s.extra()))
	s.want(nil, s.extra())
}

func TestPurgeBeforeTheRemovalOfAFile(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, purgedWeb))
	s.apply(s.want([]string{"file.extra: create"}, purgedWeb, s.extra()))
	plan, diags := New(s.load(), s.store, s.connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	t.Cleanup(func() { s.check(plan.Close()) })
	if len(plan.Changes) != 2 {
		t.Fatalf("got %d changes, want 2", len(plan.Changes))
	}
	// Nothing orders these two.
	if plan.Changes[0].Address != "package.web" {
		plan.Changes[0], plan.Changes[1] = plan.Changes[1], plan.Changes[0]
	}
	s.apply(plan)
	s.wantPurged("web", "lib")
	s.want(nil)
}

func TestPurgeIsDescribed(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.app: create", "package.web: create"}, purgedWeb, appPackage))
	text, err := s.want([]string{"package.web: delete", "package.app: delete"}).describe(time.Now())
	s.check(err)
	if got := string(text); strings.Count(got, `"purged":true`) != 1 {
		t.Errorf("got %s, want one purge", got)
	}
}

// TestPurgeOfASavedRemoval saves the removal of packages, one of which is purged.
func TestPurgeOfASavedRemoval(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, purgedWeb))
	recorded, err := s.store.Read()
	s.check(err)
	sum, err := recorded.Sum()
	s.check(err)
	removal := func(blocks ...string) *Plan {
		plan, diags := Destroy(s.load(blocks...), s.store, s.connect)
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		t.Cleanup(func() { s.check(plan.Close()) })
		return plan
	}
	saved, err := removal(purgedWeb).Save(s.configuration, sum, nil)
	s.check(err)
	if !saved.Options.Destroy || !strings.Contains(saved.Text, purgeText) || !strings.Contains(string(saved.JSON), `"purged":true`) {
		t.Errorf("got %+v, want a removal that tells the purge", saved)
	}
	again := removal(purgedWeb)
	s.check(saved.Check(again))
	s.apply(again)
	s.wantPurged("web", "lib")
}
