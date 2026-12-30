// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	// grant is in the terms of a licence, not in a reference to a licence
	// that is elsewhere.
	grant = regexp.MustCompile(`(?i)permission\s+(is|to)\b|redistribut|used\s+freely`)
	terms = regexp.MustCompile(`(?i)permission|redistribut|used\s+freely|warrant|liab`)
)

// readSources returns the SPDX identifiers of the files of a package, and the
// licences written in their comments: code copied from elsewhere often has its
// licence there only.
func readSources(pkg goPackage) (identifiers []string, notices []text, err error) {
	for _, file := range slices.Concat(pkg.GoFiles, pkg.SFiles, pkg.HFiles) {
		source, err := os.ReadFile(filepath.Join(pkg.Dir, file))
		if err != nil {
			return nil, nil, err
		}
		for _, comment := range comments(string(source)) {
			for line := range strings.Lines(comment) {
				id, ok := strings.CutPrefix(line, "SPDX-License-Identifier:")
				if id = strings.TrimSpace(id); ok && !slices.Contains(identifiers, id) {
					identifiers = append(identifiers, id)
				}
			}
			if notice := noticeOf(comment); notice != "" {
				notices = append(notices, text{pkg.ImportPath + "/" + file, notice})
			}
		}
	}
	return identifiers, notices, nil
}

// comments returns the comments of a source in Go or in assembly, those of
// consecutive lines together.
func comments(source string) []string {
	var found, current []string
	flush := func() {
		if len(current) > 0 {
			found = append(found, strings.Join(current, "\n"))
		}
		current = nil
	}
	block := false
	for line := range strings.Lines(source) {
		line = strings.TrimSpace(line)
		if !block {
			if rest, ok := strings.CutPrefix(line, "//"); ok {
				current = append(current, strings.TrimSpace(rest))
				continue
			}
			flush()
			if line, block = strings.CutPrefix(line, "/*"); !block {
				continue
			}
		}
		line, _, closed := strings.Cut(line, "*/")
		current = append(current, strings.TrimSpace(strings.TrimLeft(line, "*")))
		if closed {
			block = false
			flush()
		}
	}
	flush()
	return found
}

// noticeOf returns the licence that a comment contains, from the paragraph of
// the copyright to the last one that has terms, or nothing.
func noticeOf(comment string) string {
	if !hasCopyright(comment) || !grant.MatchString(comment) {
		return ""
	}
	var paragraphs []string
	var current []string
	for _, line := range append(strings.Split(comment, "\n"), "") {
		if strings.Trim(line, "=") != "" {
			current = append(current, line)
		} else if len(current) > 0 {
			paragraphs = append(paragraphs, strings.Join(current, "\n"))
			current = nil
		}
	}
	first := slices.IndexFunc(paragraphs, hasCopyright)
	last := first
	for i, paragraph := range paragraphs {
		if i > first && terms.MatchString(paragraph) {
			last = i
		}
	}
	return strings.Join(paragraphs[first:last+1], "\n\n")
}

func hasCopyright(s string) bool { return strings.Contains(strings.ToLower(s), "copyright") }
