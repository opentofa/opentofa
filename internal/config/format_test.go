// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFormat(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"empty", "", ""},
		{"spaces", "locals{\na=1 # one\n   bb  =[ 1,2 ]\n}\n", "locals {\n  a  = 1 # one\n  bb = [1, 2]\n}\n"},
		{"already formatted", "locals {\n  a = 1\n}\n", "locals {\n  a = 1\n}\n"},
		{"empty lines", "a=1\n\n\n\nbb=2\n", "a = 1\n\n\n\nbb = 2\n"},
		{"no line break at the end", "a=1", "a = 1"},
		{"line breaks of Windows", "a=1\r\nbb=<<E\r\n x \r\nE\r\n", "a  = 1\r\nbb = <<E\r\n x \r\nE\r\n"},
		{"byte order mark", "\ufeffa=1\n", "a = 1\n"},
		{"text of several lines", "a=<<-E\n     b\n   ${ c }  \n  E\n", "a = <<-E\n     b\n   ${c}  \n  E\n"},
		{"interpolation alone", "a=\"${b}\"\n", "a = \"${b}\"\n"},
		{"block without quotes", "host web1 {}\n", "host web1 {}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, diags := Format([]byte(tt.text), "main.hcl")
			if diags.HasErrors() || string(got) != tt.want {
				t.Fatalf("got %q and %v, want %q", got, diags, tt.want)
			}
			if again, diags := Format(got, "main.hcl"); diags.HasErrors() || string(again) != tt.want {
				t.Errorf("the second time: got %q and %v, want %q", again, diags, tt.want)
			}
		})
	}
}

func TestFormatRefuses(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"wrong syntax", "locals {\n  a =\n}\n", "main.hcl:2,"},
		// Without its space, this is the number 0.1.
		{"other tokens", "a = b.0 .1\n", "more than its spaces"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, diags := Format([]byte(tt.text), "main.hcl")
			if got != nil || !diags.HasErrors() || !strings.Contains(diags.Error(), tt.want) {
				t.Errorf("got %q and %v, want %q", got, diags, tt.want)
			}
		})
	}
}

// TestFormatRepository checks that the files of the repository are formatted, and
// that they are found again once their spaces are changed.
func TestFormatRepository(t *testing.T) {
	count := 0
	for _, dir := range []string{"examples", "lab"} {
		paths, err := ToFormat(filepath.Join("..", "..", dir), true, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			count++
			text, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got, diags := Format(text, path); diags.HasErrors() || string(got) != string(text) {
				t.Errorf("%s is not formatted: %v", path, diags)
			}
			var changed strings.Builder
			end := ""
			for line := range strings.Lines(string(text)) {
				switch _, mark, begins := strings.Cut(strings.TrimSpace(line), "<<"); {
				case end != "":
					if strings.TrimSpace(line) == end {
						end = ""
					}
				case begins:
					end = strings.TrimPrefix(mark, "-")
				default:
					line = " \t" + strings.TrimLeft(strings.Replace(line, " = ", "=", 1), " ")
				}
				changed.WriteString(line)
			}
			if got, diags := Format([]byte(changed.String()), path); diags.HasErrors() || string(got) != string(text) {
				t.Errorf("%s: got %q and %v, want its text", path, got, diags)
			}
		}
	}
	if count < 40 {
		t.Errorf("got %d files, want those of the repository", count)
	}
}

func TestToFormat(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{
		"main.hcl", "app.conf.tpl", ".tofa.lock.hcl", ".tofa/state.hcl", "tests/a.hcl", "tests/deep/b.hcl",
		"units/web/main.hcl", "units/web/tests/c.hcl", "cache/modules/m.hcl", "empty/README.md",
	} {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"link.hcl": "app.conf.tpl", "loop": ".", "stored": "cache/modules", "linked/tests": "../tests"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, link)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		path      string
		recursive bool
		want      []string
		err       string
	}{
		{".", false, []string{"link.hcl", "main.hcl", "tests/a.hcl"}, ""},
		{".", true, []string{"link.hcl", "linked/tests/a.hcl", "main.hcl", "tests/a.hcl", "tests/deep/b.hcl", "units/web/main.hcl", "units/web/tests/c.hcl"}, ""},
		{"linked", false, []string{"linked/tests/a.hcl"}, ""},
		{"main.hcl", false, []string{"main.hcl"}, ""},
		{"units", false, nil, "has no .hcl nor .tfvars file"},
		{"empty", true, nil, "has no .hcl nor .tfvars file"},
		{"app.conf.tpl", false, nil, "is not a configuration file"},
		{".tofa.lock.hcl", false, nil, "is not a configuration file"},
		{"cache/modules/m.hcl", false, nil, "in the cache"},
		{"stored", true, nil, "in the cache"},
		{"missing", false, nil, "no such file"},
	}
	for _, tt := range tests {
		got, err := ToFormat(filepath.Join(dir, tt.path), tt.recursive, filepath.Join(dir, "cache"))
		for i := range got {
			got[i], _ = filepath.Rel(dir, got[i])
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s, recursive %t: got %v, want %v", tt.path, tt.recursive, got, tt.want)
		}
		if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
			t.Errorf("%s, recursive %t: got %v, want %q", tt.path, tt.recursive, err, tt.err)
		}
	}
}
