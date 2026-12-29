// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/resource/resourcetest"
)

func TestSurvey(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	want := []string{
		"file /etc/shared/tool 0644 root web",
		"directory /etc/systemd/system/tool.service.d 0755 root web added",
		"file /etc/systemd/system/tool.service.d/limits.conf 0644 root web added",
		"file /etc/tool/big added: it is too large",
		"file /etc/tool/blob added: it is not a text",
		"directory /etc/tool/closed 0750 root web added",
		"file /etc/tool/closed/b.conf 0644 root web added secret: others cannot read it on the machine",
		"file /etc/tool/conf.d/old.conf.dpkg-old added: it is a copy that a package manager or an editor left",
		"file /etc/tool/conf.d/password.conf 0644 root web added secret: its name is the one of a secret no line end",
		"file /etc/tool/conf.d/site.conf 0644 root web added no line end",
		"file /etc/tool/gone.conf: it was removed from the machine",
		"file /etc/tool/latin\uFFFD added: its name is not text",
		"directory /etc/tool/new 0755 root web added",
		"file /etc/tool/new/a.conf 0644 root web added",
		"file /etc/tool/none added: it cannot be read",
		"symlink /etc/tool/outside -> added",
		"file /etc/tool/pipe added: it is a special file",
		"file /etc/tool/tool.conf 0640 root web secret: others cannot read it on the machine",
	}
	for _, family := range resourcetest.Families {
		t.Run(family, func(t *testing.T) {
			root := resourcetest.New(t, family)
			survey, err := Package{}.Survey(root, "tool")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, found := range survey.Found {
				got = append(got, describeFound(found))
			}
			if !slices.Equal(got, want) {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			parts := []string{"tool-common"}
			if family == "pacman" {
				parts = nil
			}
			if survey.Version != "1.0" || !slices.Equal(survey.Parts, parts) || !slices.Equal(survey.Units, []string{"tool.service"}) || survey.Truncated {
				t.Errorf("got the version %s, the parts %q, the units %q, truncated %t", survey.Version, survey.Parts, survey.Units, survey.Truncated)
			}
			if survey, err := (Package{}).Survey(root, "nope"); survey != nil || err != nil {
				t.Errorf("got %v (%v), want nothing for a package that is not installed", survey, err)
			}
		})
	}
}

func describeFound(found Found) string {
	text := found.Type + " " + found.Path
	if found.Type == "symlink" {
		text += " ->"
	}
	for _, name := range []string{"mode", "owner", "group"} {
		if value := found.Attributes[name]; value != "" {
			text += " " + value
		}
	}
	if found.Added {
		text += " added"
	}
	if found.Secret != "" {
		text += " secret: " + found.Secret
	}
	if found.Problem != "" {
		return text + ": " + found.Problem
	}
	if found.Type == "file" && !found.LineEnd {
		text += " no line end"
	}
	return text
}

func TestSurveyChangesNothing(t *testing.T) {
	root := resourcetest.New(t, "apt")
	list := func() (text string) {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := entry.Info()
			text += fmt.Sprintln(path, info.Mode(), info.Size(), info.ModTime())
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	before := list()
	if _, err := (Package{}).Survey(root, "tool"); err != nil {
		t.Fatal(err)
	}
	if after := list(); after != before {
		t.Errorf("got:\n%s\nwant:\n%s", after, before)
	}
}

func TestSurveyStops(t *testing.T) {
	root := resourcetest.New(t, "apt")
	for i := range maxFound {
		write(t, filepath.Join(root, "etc/tool", fmt.Sprintf("a%d", i)), "")
	}
	survey, err := Package{}.Survey(root, "tool")
	if err != nil || !survey.Truncated || len(survey.Found) != maxFound {
		t.Errorf("got %d (%v), want it to stop at %d", len(survey.Found), err, maxFound)
	}
}

func TestSurveyOfASharedDirectory(t *testing.T) {
	s := &surveyor{root: t.TempDir(), parts: map[string]bool{"openssh-server": true, "openssh-client": true}, owners: map[string][]string{
		"/etc/ssh":               {"openssh-server", "openssh-client", "systemd", "ssh-import-id"},
		"/etc/ssh/a.d":           {"openssh-server"},
		"/etc/ssh/b.d":           {"openssh-client"},
		"/etc/ssh/c.d":           {"ssh-import-id"},
		"/etc/default":           {"openssh-server", "cron"},
		"/etc/default/cron.d":    {"cron"},
		"/etc/server":            {"openssh-server", "other"},
		"/etc/server/a.d":        {"other"},
		"/etc/systemd":           {"systemd"},
		"/etc/systemd/user":      {"systemd"},
		"/etc/openssh-server/ab": {"other"},
	}}
	for path := range s.owners {
		if err := os.MkdirAll(s.inside(path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := s.directories(), []string{"/etc/ssh", "/etc/ssh/a.d", "/etc/ssh/b.d"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSurveyUnitsOfATemplate(t *testing.T) {
	fakeCommands(t, map[string]string{"systemctl": `[ "$*" = "list-units --all --full --plain --no-legend -- none-of-tofa@*.service" ] || exit 1
echo 'none-of-tofa@a.service loaded active running A'
echo 'none-of-tofa@$(reboot).service loaded active running B'
echo 'other.service loaded active running C'
`})
	s := &surveyor{root: "/", parts: map[string]bool{"tool": true}, owners: map[string][]string{"/usr/lib/systemd/system/none-of-tofa@.service": {"tool"}}}
	if got := s.units(); !slices.Equal(got, []string{"none-of-tofa@a.service"}) {
		t.Errorf("got %q", got)
	}
}

func TestSurveyWithoutWhatIsEnabled(t *testing.T) {
	s := &surveyor{root: t.TempDir(), parts: map[string]bool{"systemd": true}, owners: map[string][]string{
		"/etc/systemd/system":                         {"systemd"},
		"/etc/systemd/system/multi-user.target.wants": {"systemd"},
	}, walked: map[string]bool{}, added: map[string]bool{}, survey: &Survey{}}
	for _, directory := range []string{"multi-user.target.wants", "a.target.wants", "a.service.requires"} {
		if err := os.MkdirAll(s.inside("/etc/systemd/system/"+directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range []string{"alias.service", "multi-user.target.wants/a.service", "a.target.wants/a.service"} {
		if err := os.Symlink("/usr/lib/systemd/system/a.service", s.inside("/etc/systemd/system/"+link)); err != nil {
			t.Fatal(err)
		}
	}
	write(t, s.inside("/etc/systemd/system/mine.service"), "[Service]\n")
	for _, directory := range s.directories() {
		s.walk(directory)
	}
	if found := s.survey.Found; len(found) != 1 || found[0].Path != "/etc/systemd/system/mine.service" {
		t.Errorf("got %+v, want only what somebody wrote", found)
	}
}
