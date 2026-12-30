// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/transport"
)

// server is a machine whose package web brings a program, a configuration
// file and a service that starts at once. The packages web and app need lib.
type server struct {
	*lab
	dir string
}

func newServer(t *testing.T) server {
	t.Helper()
	dir := t.TempDir()
	for name, script := range map[string]string{
		"dpkg-query": `for name; do :; done
case "$*" in
*--listfiles*) shift; for name; do case $name in web) echo "$FAKE/program"; echo "$FAKE/conf" ;; *) echo "$FAKE/$name" ;; esac; done ;;
*Package*) echo "installed dpkg amd64 1"; [ ! -f "$FAKE/version" ] || echo "installed web amd64 $(cat "$FAKE/version")"
  for name in app lib; do [ ! -f "$FAKE/$name" ] || echo "installed $name amd64 $(cat "$FAKE/$name")"; done ;;
*" dpkg") echo "installed 1" ;;
*" web") [ -f "$FAKE/version" ] && echo "installed $(cat "$FAKE/version")" ;;
*) [ -f "$FAKE/$name" ] && echo "installed $(cat "$FAKE/$name")" ;;
esac || exit 1`,
		"apt-get": `for name; do :; done
case " $* " in
*" --simulate "*autoremove*) [ -f "$FAKE/version" ] || [ -f "$FAKE/app" ] || [ ! -f "$FAKE/lib" ] || echo "Remv lib" ;;
*" --simulate "*install*) echo "Inst $name" ;;
*" --simulate "*remove*) echo "Remv $name" ;;
*" --simulate "*purge*) echo "Purg $name" ;;
*" install lib "*) echo 1.0 >"$FAKE/lib" ;;
*" install "*) [ -f "$FAKE/lib" ] || echo 1.0 >"$FAKE/lib"
  case $name in
  web) echo 1.0 >"$FAKE/version"; echo program >"$FAKE/program"; echo default >"$FAKE/conf"; touch "$FAKE/running" ;;
  *) echo 1.0 >"$FAKE/$name" ;;
  esac ;;
*" purge "*) cd "$FAKE" || exit 2
  echo "$name" >>purged
  case $name in web) rm -f ./version ./program ./running ./conf ./extra ;; app) rm ./app ;; lib) rm ./lib ;; esac ;;
*" remove web "*) rm -f "$FAKE/version" "$FAKE/program" "$FAKE/running" ;;
*" remove "*) rm "$FAKE/$name" ;;
esac`,
		"systemctl": `case $1 in
show) if [ -f "$FAKE/version" ]; then echo LoadState=loaded; else echo LoadState=not-found; fi
  if [ -f "$FAKE/running" ]; then echo ActiveState=active; fi ;;
start) touch "$FAKE/running" ;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAKE", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return server{newLab(t), dir}
}

const (
	webPackage = "resource \"package\" \"web\" {\n  host = host.me\n  name = \"web\"\n}\n"
	webService = "resource \"service\" \"web\" {\n  host = host.me\n  name = \"web\"\n  running = true\n  depends_on = [package.web]\n}\n"
)

func (s server) conf() string {
	return "resource \"file\" \"conf\" {\n  host = host.me\n  path = \"" + s.dir + "/conf\"\n  content = \"mine\\n\"\n  depends_on = [package.web]\n}\n"
}

func (s server) put(name, content string) {
	s.Helper()
	s.check(os.WriteFile(filepath.Join(s.dir, name), []byte(content), 0o644))
}

func TestPackageBringsFilesAndServices(t *testing.T) {
	s := newServer(t)
	all := []string{webPackage, s.conf(), webService}
	// The file and the service appear during the apply, which expects it.
	s.apply(s.want([]string{"package.web: create", "file.conf: create", "service.web: create"}, all...))
	if content, err := os.ReadFile(filepath.Join(s.dir, "conf")); err != nil || string(content) != "mine\n" {
		t.Errorf("got %q (%v)", content, err)
	}
	s.want(nil, all...)

	s.apply(s.want([]string{"service.web: forget", "file.conf: delete", "package.web: delete"}))
	if _, err := os.Stat(filepath.Join(s.dir, "version")); err == nil {
		t.Error("the package is still there")
	}
	s.want(nil)
}

func TestPackageDrift(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	// A file that becomes managed on its own is not a drift of the package.
	s.apply(s.want([]string{"file.conf: update"}, webPackage, s.conf()))

	s.put("program", "altered\n")
	plan := s.want([]string{"package.web: refresh"}, webPackage, s.conf())
	s.wantShown(plan, "drift: changed outside", "/program", "only the state changes", "Plan: 1 to refresh.")
	s.apply(plan)
	s.want(nil, webPackage, s.conf())

	s.put("version", "1.1\n")
	s.put("program", "new\n")
	plan = s.want([]string{"package.web: refresh"}, webPackage, s.conf())
	s.wantShown(plan, "version: 1.0 -> 1.1")
	var text strings.Builder
	s.check(plan.Show(&text))
	if strings.Contains(text.String(), "/program") {
		t.Errorf("got the files of another version:\n%s", text.String())
	}
}

func TestAdoptedPackageIsKept(t *testing.T) {
	s := newServer(t)
	s.put("version", "1.0\n")
	s.put("program", "program\n")
	s.apply(s.want([]string{"package.web: adopt"}, webPackage))
	s.apply(s.want([]string{"package.web: forget"}))
	if _, err := os.Stat(filepath.Join(s.dir, "version")); err != nil {
		t.Error("a package that was there before was removed")
	}
}

func TestServiceStoppedOutside(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create", "service.web: create"}, webPackage, webService))
	s.check(os.Remove(filepath.Join(s.dir, "running")))
	plan := s.want([]string{"service.web: update"}, webPackage, webService)
	s.wantShown(plan, "drift: changed outside", "running: false -> true")
	s.apply(plan)
	s.want(nil, webPackage, webService)
}

func TestDestroy(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create", "file.conf: create"}, webPackage, s.conf()))
	configuration := s.load(webPackage, s.conf())
	plan, diags := Destroy(configuration, s.store, transport.Connector{}.Connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	t.Cleanup(func() { s.check(plan.Close()) })
	s.wantShown(plan, "Plan: 2 to delete.")
	s.apply(plan)
	if len(configuration.Resources) != 2 {
		t.Error("the configuration was changed")
	}
	saved, err := s.store.Read()
	s.check(err)
	if len(saved.Resources) != 0 {
		t.Errorf("got %v, want an empty state", saved.Resources)
	}
}

func TestRenamedPackageIsStillRemoved(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	renamed := strings.Replace(webPackage, `"package" "web"`, `"package" "other"`, 1)
	plan := s.want([]string{"package.other: rename"}, renamed)
	s.wantShown(plan, "was package.web", "Plan: 1 to rename.")
	s.apply(plan)
	s.want(nil, renamed)
	s.apply(s.want([]string{"package.other: delete"}))
	if _, err := os.Stat(filepath.Join(s.dir, "version")); err == nil {
		t.Error("the package was taken for one that was there before")
	}
}
