// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testProgram = "terraform-provider-test"

type entry struct {
	name, text string
	mode       os.FileMode
}

func writeArchive(t *testing.T, entries []entry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archive.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for _, one := range entries {
		header := &zip.FileHeader{Name: one.name, Method: zip.Deflate}
		header.SetMode(one.mode | 0o644)
		to, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := to.Write([]byte(one.text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUnpack(t *testing.T) {
	archive := writeArchive(t, []entry{{"LICENSE", "license", 0}, {"docs/", "", os.ModeDir}, {"docs/a.md", "a", 0}, {testProgram + "_v1.0.0_x5", "program", 0}})
	dir := filepath.Join(t.TempDir(), "package")
	if err := Unpack(archive, dir, testProgram); err != nil {
		t.Fatal(err)
	}
	program, err := findProgram(dir, []string{testProgram})
	if err != nil || filepath.Base(program) != testProgram+"_v1.0.0_x5" {
		t.Fatalf("got %q and %v", program, err)
	}
	if info, err := os.Stat(program); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Errorf("got %v and %v, want a program", info, err)
	}
	hash, err := HashPackage(dir)
	if err != nil || !strings.HasPrefix(hash, "h1:") {
		t.Errorf("got %q and %v", hash, err)
	}
	for _, change := range []func() error{
		func() error { return os.WriteFile(filepath.Join(dir, "more"), nil, 0o600) },
		func() error { return os.Rename(filepath.Join(dir, "more"), filepath.Join(dir, "LICENSE")) },
	} {
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if changed, err := HashPackage(dir); err != nil || changed == hash {
			t.Errorf("got %q and %v, want another hash", changed, err)
		}
	}
}

func TestUnpackRefuses(t *testing.T) {
	program := entry{testProgram, "program", 0}
	tests := []struct {
		name    string
		entries []entry
		want    string
	}{
		{"path outside", []entry{program, {"../outside", "x", 0}}, `the name "../outside"`},
		{"path that goes back", []entry{program, {"a/../../outside", "x", 0}}, "the name"},
		{"absolute path", []entry{program, {"/outside", "x", 0}}, "the name"},
		{"path of another system", []entry{program, {`..\outside`, "x", 0}}, "the name"},
		{"link", []entry{program, {"link", "/etc", os.ModeSymlink}}, "which is not a file"},
		{"link in place of the program", []entry{{testProgram, "/bin/sh", os.ModeSymlink}}, "which is not a file"},
		{"device", []entry{program, {"device", "", os.ModeDevice}}, "which is not a file"},
		{"same name twice", []entry{program, program}, "file exists"},
		{"no program", []entry{{"README.md", "x", 0}}, "has 0 programs"},
		{"two programs", []entry{program, {testProgram + "_v2", "x", 0}}, "has 2 programs"},
		{"program that is not at the root", []entry{{"bin/" + testProgram, "x", 0}}, "has 0 programs"},
		{"program of another provider", []entry{{testProgram + "s", "x", 0}}, "has 0 programs"},
		{"too many files", []entry{program, {"a", "", 0}, {"b", "", 0}, {"c", "", 0}}, "more than 3 files"},
		{"too large", []entry{program, {"a", strings.Repeat("0", 60), 0}, {"b", strings.Repeat("0", 60), 0}}, "too large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parent := t.TempDir()
			err := unpack(writeArchive(t, tt.entries), filepath.Join(parent, "package"), []string{testProgram}, 3, 100)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want an error with %q", err, tt.want)
			}
			if entries, err := os.ReadDir(parent); err != nil || len(entries) > 1 {
				t.Errorf("got %v and %v, want nothing outside", entries, err)
			}
		})
	}
}
