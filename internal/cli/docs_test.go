// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"strings"
	"testing"
)

func TestDocs(t *testing.T) {
	dir := configure(t, `# SPDX-License-Identifier: MIT

# Serves a <site>.

providers {
  random = { source = "./missing" }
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

## Providers

- ` + "`random`, from `./missing`" + `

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
	_, stderr = run(t, ExitUsage, "", "docs", "-var", "a=b")
	wantContains(t, stderr, "no -var")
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
