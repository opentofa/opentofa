// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocs(t *testing.T) {
	dir := configure(t, `# SPDX-License-Identifier: MIT

# Serves a <site>.

providers {
  random = { source = "./missing" }
  tls    = { source = "hashicorp/tls", version = "~> 4.0" }
}
module "inner" { source = "../missing" }

variable "host" { type = host }
variable "text" {
  description = "One | two\nand `+"`code`"+`."
  type        = string
  default     = <<-EOT
    a | b
    <!-- END_TOFA_DOCS -->
  EOT
  validation {
    condition     = var.text != "|"
    error_message = "Not a |."
  }
  validation {
    condition = var.text != ""
  }
}
variable "password" {
  description = "Password."
  default     = "hidden"
  sensitive   = true
  validation {
    condition = var.password != "hidden"
  }
}
output "url" { value = var.undeclared }
output "secret" {
  value     = var.password
  sensitive = true
}
resource "random_id" "a" {}
data "tls_certificate" "a" {}
action "command" "a" {
  for_each     = var.names
  host         = var.host
  triggered_by = [file.a]
}
action "command" "b" { host = var.host }
`)
	want := `Serves a \<site\>.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| ` + "`host`" + ` |  | ` + "`host`" + ` | *required* |
| ` + "`text`" + ` | One \| two and ` + "`code`" + `. | ` + "`string`" + ` | <code>&#34;a &#124; b&#92;n&#60;&#33;&#45;&#45; END&#95;TOFA&#95;DOCS &#45;&#45;&#62;&#92;n&#34;</code> |
| ` + "`password`" + ` | Password. *Sensitive.* | ` + "`any`" + ` | *not shown* |

A wrong value is refused, with one of these messages:

- ` + "`text`" + `: Not a \|.
- ` + "`text`: `var.text != \"\"`" + ` must be true
- ` + "`password`" + `: a condition without a message

## Outputs

| Name | Description |
| --- | --- |
| ` + "`url`" + ` |  |
| ` + "`secret`" + ` | *Sensitive.* |

## Actions

` + "`NAME` is the name of the `module`" + ` block that calls this module.

| Command | Also done after a change of |
| --- | --- |
| ` + "`tofa run 'module.NAME.action.command.a[\"KEY\"]'` | `file.a`" + ` |
| ` + "`tofa run module.NAME.action.command.b`" + ` | nothing: only on demand |

## Types of resources

` + "`random_id`" + `

## Types of data sources

` + "`tls_certificate`" + `

## Providers

- ` + "`random`, from `./missing`" + `
- ` + "`tls`, from `hashicorp/tls`, version `~> 4.0`" + `

## Modules it calls

- ` + "`inner`, from `../missing`" + `
`
	for range 3 {
		stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "docs")
		if stdout != want || stderr != "" {
			t.Fatalf("got %q and\n%s\nwant\n%s", stderr, stdout, want)
		}
	}
}

func TestDocsOfAConfiguration(t *testing.T) {
	dir := configure(t, "host \"a\" { address = \"nowhere.invalid\" }\naction \"command\" \"a\" { host = host.a }\n")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "docs")
	if want := "## Variables\n\nNone.\n\n## Outputs\n\nNone.\n"; !strings.HasPrefix(stdout, want) {
		t.Errorf("got %q, want %q first", stdout, want)
	}
	wantContains(t, stdout, "`tofa run action.command.a`")
}

func TestDocsErrors(t *testing.T) {
	_, stderr := run(t, ExitError, "", "-chdir="+configure(t, "\nvariable \"a\" {\n  typ = string\n}\n"), "docs")
	wantContains(t, stderr, "main.hcl line 3")
	_, stderr = run(t, ExitError, "", "-chdir="+t.TempDir(), "docs")
	wantContains(t, stderr, "No configuration file")
	_, stderr = run(t, ExitError, "", "docs", "-var", "a=b")
	wantContains(t, stderr, "not defined: -var")
}

func TestProse(t *testing.T) {
	tests := []struct{ text, want string }{
		{"a final * matches sshd_config", "a final * matches sshd_config"},
		{"*a* _b_ ~c~ [d](e)", `\*a\* \_b\_ \~c\~ \[d\](e)`},
		{`a\b & c &amp; <d>`, `a\\b & c \&amp; \<d\>`},
		{"run `a_b` now", "run `a_b` now"},
		{"one ` alone", "one \\` alone"},
		{"``", "\\`\\`"},
		{"`a|b`", "<code>a&#124;b</code>"},
	}
	for _, tt := range tests {
		if got := prose(tt.text); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestInsertDocs(t *testing.T) {
	const begin, end = docsBegin + "\n", docsEnd + "\n"
	tests := []struct{ name, text, want string }{
		{"keeps the rest", "# T\n\n" + begin + "old\n" + end + "\nafter", "# T\n\n" + begin + "\nnew\n\n" + end + "\nafter"},
		{"nothing between", begin + docsEnd, begin + "\nnew\n\n" + docsEnd},
		{"end of line of windows", "a\r\n" + docsBegin + "\r\n" + docsEnd + "\r\nb\r\n", "a\r\n" + docsBegin + "\r\n\r\nnew\r\n\r\n" + docsEnd + "\r\nb\r\n"},
		{"marker in a sentence", "Write " + docsEnd + " here.\n" + begin + end, "Write " + docsEnd + " here.\n" + begin + "\nnew\n\n" + end},
		{"no marker", "# T\n", ""},
		{"empty", "", ""},
		{"only the first", begin + "text\n", ""},
		{"only the last", "text\n" + end, ""},
		{"wrong order", end + "text\n" + begin, ""},
		{"twice", begin + end + "text\n" + begin + end, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := insertDocs(tt.text, "new\n")
			if got != tt.want || (err != nil) != (tt.want == "") {
				t.Errorf("got %q and %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestDocsInReadme(t *testing.T) {
	dir := configure(t, "variable \"a\" {}\n")
	readme := filepath.Join(dir, "README.md")
	read := func() string {
		t.Helper()
		text, err := os.ReadFile(readme)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	_, stderr := run(t, ExitError, "", "-chdir="+dir, "docs", "-check")
	wantContains(t, stderr, "README.md is missing")
	if _, err := os.Stat(readme); !os.IsNotExist(err) {
		t.Errorf("got %v, want -check to write nothing", err)
	}
	run(t, ExitOK, "", "-chdir="+dir, "docs", "-write")
	wantContains(t, read(), "# "+filepath.Base(dir)+"\n\n"+docsBegin+"\n\n## Variables\n")
	created := read()
	for _, option := range []string{"-check", "-write"} {
		stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "docs", option)
		wantContains(t, stdout, "up to date")
	}
	if read() != created {
		t.Errorf("got %q, want the file as created", read())
	}

	write(readme, "Before.\n"+created+"After.\n")
	write(filepath.Join(dir, "main.hcl"), "variable \"b\" {}\n")
	stale := read()
	if err := os.Chmod(readme, 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "docs", "-check")
	wantContains(t, stderr, "out of date")
	if read() != stale {
		t.Error("-check changed the file")
	}
	run(t, ExitOK, "", "-chdir="+dir, "docs", "-write")
	if want := strings.ReplaceAll(stale, "`a`", "`b`"); read() != want {
		t.Errorf("got %q, want %q", read(), want)
	}
	if info, err := os.Stat(readme); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("got %v and %v, want the permissions kept", info.Mode(), err)
	}
	run(t, ExitOK, "", "-chdir="+dir, "docs", "-check")

	write(filepath.Join(dir, "main.hcl"), "variable \"b\" {\n")
	written := read()
	run(t, ExitError, "", "-chdir="+dir, "docs", "-write")
	if read() != written {
		t.Error("a wrong file changed the documentation")
	}
	write(filepath.Join(dir, "main.hcl"), "variable \"b\" {}\n")

	write(readme, "Written by hand.\n")
	for _, option := range []string{"-check", "-write"} {
		_, stderr = run(t, ExitError, "", "-chdir="+dir, "docs", option)
		wantContains(t, stderr, docsBegin+"\n"+docsEnd)
		if read() != "Written by hand.\n" {
			t.Errorf("%s changed a file without markers: %q", option, read())
		}
	}

	other := filepath.Join(dir, "other.md")
	write(other, docsBegin+"\n"+docsEnd+"\n")
	if err := errors.Join(os.Remove(readme), os.Symlink("other.md", readme)); err != nil {
		t.Fatal(err)
	}
	run(t, ExitOK, "", "-chdir="+dir, "docs", "-write")
	if info, err := os.Lstat(readme); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("got %v and %v, want the link kept", info.Mode(), err)
	}
	if left, err := filepath.Glob(filepath.Join(dir, ".tofa-*")); err != nil || len(left) > 0 {
		t.Errorf("got the temporary files %v, %v", left, err)
	}
	run(t, ExitError, "", "-chdir="+dir, "docs", "-write", "-check")
}
