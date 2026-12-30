// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSystemd knows one service, web. $FAKE has a file for each of its
// states.
func fakeSystemd(t *testing.T) (dir string) {
	t.Helper()
	return fakeCommands(t, map[string]string{"systemctl": `for name; do :; done
if [ "$1" = show ]; then
  [ "$name" = web ] || { printf 'LoadState=not-found\nActiveState=inactive\nUnitFileState=\n'; exit; }
  echo LoadState=loaded
  if [ -f "$FAKE/running" ]; then echo ActiveState=active; else echo ActiveState=failed; fi
  if [ -f "$FAKE/enabled" ]; then echo UnitFileState=enabled; else echo UnitFileState=disabled; fi
  exit
fi
echo "$*" >>"$FAKE/log"
case $1 in
start) [ ! -f "$FAKE/broken" ] || { echo "Job failed" >&2; exit 1; }; touch "$FAKE/running" ;;
stop) rm -f "$FAKE/running" ;;
enable) touch "$FAKE/enabled" ;;
disable) rm -f "$FAKE/enabled" ;;
esac
`})
}

func TestService(t *testing.T) {
	dir := fakeSystemd(t)
	steps := []struct{ arguments, want map[string]string }{
		{map[string]string{"running": "true"}, map[string]string{"running": "true", "enabled": "false"}},
		{map[string]string{"enabled": "true"}, map[string]string{"running": "true", "enabled": "true"}},
		{map[string]string{"running": "false", "enabled": "false"}, map[string]string{"running": "false", "enabled": "false"}},
	}
	for _, step := range steps {
		step.arguments["name"], step.want["name"] = "web", "web"
		if err := (Service{}).Write("/", declared(step.arguments)); err != nil {
			t.Fatal(err)
		}
		if got, err := (Service{}).Read("/", "web"); err != nil || !got.Equal(declared(step.want)) {
			t.Errorf("%v: got %v (%v), want %v", step.arguments, got, err, step.want)
		}
	}
	write(t, filepath.Join(dir, "broken"), "")
	err := Service{}.Write("/", declared(map[string]string{"name": "web", "running": "true"}))
	if err == nil || !strings.Contains(err.Error(), "Job failed") {
		t.Errorf("got %v, want the message of systemctl", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "running")); err == nil {
		t.Error("the service runs")
	}
	if got, err := (Service{}).Read("/", "none"); err != nil || got != nil {
		t.Errorf("got %v (%v), want no service", got, err)
	}
	if _, err := (Service{}).Read(t.TempDir(), "web"); err == nil {
		t.Error("a service was read on a system that does not run")
	}
}

func TestServiceArguments(t *testing.T) {
	arguments := Service{}.Arguments()
	for value, valid := range map[string]bool{"nginx": true, "getty@tty1.service": true, "--now": false, "a b": false} {
		if got := arguments["name"].Check(value) == ""; got != valid {
			t.Errorf("name %q: got valid %t, want %t", value, got, valid)
		}
	}
	if arguments["running"].Check("yes") == "" {
		t.Error("yes is not a boolean")
	}
}

func TestServiceStoppedOnDelete(t *testing.T) {
	dir := fakeSystemd(t)
	arguments := map[string]string{"name": "web", "running": "true", "stop_on_delete": "true"}
	object := Service{}.Object(arguments)
	if _, ok := object.Attributes["stop_on_delete"]; ok || !(Service{}).CanDelete(object.Options) {
		t.Errorf("got %+v, want an option", object)
	}
	if err := (Service{}).DeleteWith("/", "web", object.Options); err != nil {
		t.Fatal(err)
	}
	if log, err := os.ReadFile(filepath.Join(dir, "log")); err != nil || !strings.Contains(string(log), "disable --now -- web") {
		t.Errorf("got %q (%v), want the service disabled and stopped", log, err)
	}
	arguments["stop_on_delete"] = "false"
	options := Service{}.Object(arguments).Options
	if (Service{}).CanDelete(options) || (Service{}).DeleteWith("/", "web", options) == nil {
		t.Error("a service is left as it is unless it asks to be stopped")
	}
}
