// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func first(before, _, _ string) string { return before }

// TestManualPages checks that each command has a page that tells its options and
// its subcommands. What the options are is compared by TestHelpTellsEveryOption.
func TestManualPages(t *testing.T) {
	pages := ManPages()
	if len(pages) != len(allCommands())+1 {
		t.Errorf("got %d pages, want one for tofa and one for each of the %d commands", len(pages), len(allCommands()))
	}
	for _, one := range allCommands() {
		page, ok := pages["tofa-"+strings.ReplaceAll(one.name, " ", "-")+".1"]
		if !ok {
			t.Errorf("%s has no page", one.name)
			continue
		}
		for _, option := range one.allOptions() {
			if !strings.Contains(page, "\n.TP\n\\fB"+escaped(first(option.parts()))+"\\fR") {
				t.Errorf("the page of %s does not tell about -%s", one.name, option.name)
			}
		}
		for _, sub := range one.subcommands {
			if !strings.Contains(page, "\n.BR "+escaped(sub.page())+" (1)\n") {
				t.Errorf("the page of %s does not tell about %s", one.name, sub.name)
			}
		}
		for _, name := range one.related {
			if found, left := findIn(commands(), strings.Fields(name)); found == nil || len(left) > 0 {
				t.Errorf("the page of %s refers to the unknown command %q", one.name, name)
			}
		}
	}
	for _, one := range commands() {
		if !strings.Contains(pages["tofa.1"], "\n.BR "+escaped(one.page())+" (1)\n") {
			t.Errorf("the page of tofa does not tell about %s", one.name)
		}
	}
}

// request is a line that roff obeys, among those that the pages have.
var request = regexp.MustCompile(`^\.(TH|SH|TP|PP|B|BR|\\")( |$)`)

func TestManualPagesOnlyHaveTheirOwnRequests(t *testing.T) {
	for name, page := range ManPages() {
		for line := range strings.Lines(page) {
			line = strings.TrimSuffix(line, "\n")
			if strings.HasPrefix(line, "'") || strings.HasPrefix(line, ".") && !request.MatchString(line) || line == "" || strings.ContainsFunc(line, func(r rune) bool { return r > '~' }) {
				t.Errorf("%s: %q is not what a page has", name, line)
			}
		}
	}
	for text, want := range map[string]string{".tofa": `\&.tofa`, `a\b`: `a\eb`, "'x'": `\(aqx\(aq`, "-out": `\-out`} {
		if got := escaped(text); got != want {
			t.Errorf("%s: got %s, want %s", text, got, want)
		}
	}
}

// TestManualTellsEveryVariable looks in the sources for the variables of the
// environment that tofa reads.
func TestManualTellsEveryVariable(t *testing.T) {
	told := map[string]bool{}
	for _, one := range variables() {
		told[one.name] = true
	}
	literal := regexp.MustCompile(`"(TOFA_[A-Z_]*[A-Z])"`)
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		text, err := os.ReadFile(path)
		for _, found := range literal.FindAllStringSubmatch(string(text), -1) {
			if !told[found[1]] {
				t.Errorf("%s reads %s, which the page of tofa does not tell", path, found[1])
			}
		}
		return err
	})
	if err != nil {
		t.Error(err)
	}
}
