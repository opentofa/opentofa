// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type entry struct {
	name, content, link string
	kind                byte
	mode                int64
}

func tarOf(t *testing.T, compressed bool, entries ...entry) []byte {
	t.Helper()
	var data bytes.Buffer
	var out io.WriteCloser = nopCloser{&data}
	if compressed {
		out = gzip.NewWriter(&data)
	}
	archive := tar.NewWriter(out)
	for _, e := range entries {
		if err := archive.WriteHeader(&tar.Header{Name: e.name, Typeflag: e.kind, Mode: e.mode, Linkname: e.link, Size: int64(len(e.content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(archive, e.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

// saved writes an archive and returns the object that extracts it.
func saved(t *testing.T, dir, name string, data []byte, strip string) *Object {
	t.Helper()
	source := filepath.Join(dir, name)
	write(t, source, string(data))
	sum, err := sumOf(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return Archive{}.Object(map[string]string{"path": filepath.Join(dir, "app"), "source": source, "sha256": sum, "strip": strip})
}

func TestArchive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app")
	tool := func(content string) []entry {
		return []entry{
			{name: "v1/", kind: tar.TypeDir, mode: 0o755},
			{name: "v1/bin/tool", kind: tar.TypeReg, mode: 0o4777, content: content},
			{name: "v1/tool", kind: tar.TypeSymlink, link: "bin/tool"},
			{name: "v1/same", kind: tar.TypeLink, link: "v1/bin/tool"},
		}
	}
	var zipped bytes.Buffer
	archive := zip.NewWriter(&zipped)
	file, err := archive.Create("v1/bin/tool")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, "three"); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	for _, step := range []struct {
		object  *Object
		content string
	}{
		{saved(t, dir, "one.tar.gz", tarOf(t, true, tool("one")...), "1"), "one"},
		{saved(t, dir, "two.tar", tarOf(t, false, tool("two")...), "1"), "two"},
		{saved(t, dir, "three.zip", zipped.Bytes(), "1"), "three"},
	} {
		if err := (Archive{}).Write("/", step.object); err != nil {
			t.Fatal(err)
		}
		if got, err := (Archive{}).Read("/", path); err != nil || !got.Satisfies(step.object) {
			t.Errorf("got %+v (%v), want %+v", got, err, step.object)
		}
		if content, err := os.ReadFile(filepath.Join(path, "bin", "tool")); err != nil || string(content) != step.content {
			t.Errorf("got %q (%v), want %q", content, err, step.content)
		}
		if step.content != "three" {
			info, err := os.Stat(filepath.Join(path, "tool"))
			if err != nil || octal(info.Mode()) != "0755" {
				t.Errorf("got %v (%v), want a link to a tool without its special bits", info, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(path, "same")); err == nil {
		t.Error("a file of the former archive is still there")
	}
	if left, err := filepath.Glob(filepath.Join(dir, ".tofa-*")); err != nil || len(left) > 0 {
		t.Errorf("got %v (%v), want no temporary directory", left, err)
	}
	for range 2 {
		if err := (Archive{}).Delete("/", path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the directory is still there")
	}
}

func TestArchiveStaysInItsDirectory(t *testing.T) {
	regular := func(name string) entry { return entry{name: name, kind: tar.TypeReg, mode: 0o644, content: "x"} }
	for name, entries := range map[string][]entry{
		"parent":            {regular("../out")},
		"through a link":    {{name: "up", kind: tar.TypeSymlink, link: ".."}, regular("up/out")},
		"hard link outside": {{name: "a", kind: tar.TypeLink, link: "../secret"}},
		"device":            {{name: "a", kind: tar.TypeChar}},
		"the mark":          {regular(archiveMark)},
		"the mark by a link": {
			{name: "d", kind: tar.TypeSymlink, link: "."},
			{name: "d/" + archiveMark, kind: tar.TypeSymlink, link: "../../secret"},
		},
		"the mark by a link inside": {
			regular("a"),
			{name: "d", kind: tar.TypeSymlink, link: "."},
			{name: "d/" + archiveMark, kind: tar.TypeSymlink, link: "a"},
		},
		"nothing": {},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "secret"), "")
			if err := (Archive{}).Write("/", saved(t, dir, "a.tar", tarOf(t, false, entries...), "0")); err == nil {
				t.Error("got no error")
			}
			if left, err := os.ReadDir(dir); err != nil || len(left) != 2 {
				t.Errorf("got %v (%v), want nothing extracted", left, err)
			}
			wantContent(t, filepath.Join(dir, "secret"), "")
		})
	}
}

func TestArchiveRefusals(t *testing.T) {
	dir := t.TempDir()
	object := saved(t, dir, "a.tar", tarOf(t, false, entry{name: "a", kind: tar.TypeReg, mode: 0o644}), "0")
	object.Attributes["sha256"] = strings.Repeat("0", 64)
	if err := (Archive{}).Write("/", object); err == nil || !strings.Contains(err.Error(), "not the declared one") {
		t.Errorf("got %v, want another sum to be refused", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "app"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := (Archive{}).Read("/", filepath.Join(dir, "app")); err == nil {
		t.Error("a directory made by someone else is accepted")
	}
	if (Archive{}).Arguments()["source"].Check("/a.tar.xz") == "" {
		t.Error("an unknown kind of archive is accepted")
	}
}
