// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/hashicorp/hcl/v2/hclwrite"
)

// argumentOrder is the order of the arguments of what is declared.
var argumentOrder = []string{"name", "path", "target", "content", "mode", "owner", "group"}

// HCL returns the declarations, for the configuration that has the host.
func (d *Discovery) HCL() string {
	d.name(func(one *declaration) bool {
		return d.used(one.address()) || one.secret != "" && d.used("var."+one.variable())
	})
	var text strings.Builder
	text.WriteString(d.header())
	for _, one := range d.declarations {
		if one.secret != "" {
			text.WriteString("\n" + one.declareVariable())
		}
		text.WriteString("\n" + d.declare(one, "host."+d.sought.Host, literal(one.content, true)))
	}
	text.WriteString(d.footer())
	return string(hclwrite.Format([]byte(text.String())))
}

func (d *Discovery) header() string {
	return "# Found on host." + printable(d.sought.Host) + ". Read it before you keep it: a secret may be left in it.\n"
}

func (d *Discovery) footer() string {
	if len(d.skipped) == 0 {
		return ""
	}
	return "\n# Not declared:\n#   " + strings.Join(d.skipped, "\n#   ") + "\n"
}

func (one *declaration) address() string { return one.typeName + "." + one.name }

// variable is the name of the variable that gives the content of a file.
func (one *declaration) variable() string { return one.name + "_content" }

// name names the blocks. A name only depends on the object, unless two objects
// would have the same one or it is used.
func (d *Discovery) name(used func(*declaration) bool) {
	count := map[string]int{}
	for _, one := range d.declarations {
		one.name = identifier(strings.TrimPrefix(one.key, "/etc/"))
		count[one.address()]++
	}
	taken := map[string]bool{}
	host := identifier(d.sought.Host)
	for _, one := range d.declarations {
		base := one.name
		sum := sha256.Sum256([]byte(one.key))
		mark := hex.EncodeToString(sum[:4])
		candidates := []string{base, base + "_" + host, base + "_" + mark, base + "_" + host + "_" + mark}
		if count[one.address()] > 1 {
			candidates = candidates[2:]
		}
		for _, one.name = range candidates {
			if !taken[one.address()] && !used(one) {
				break
			}
		}
		taken[one.address()] = true
	}
}

var notInName = regexp.MustCompile(`[^A-Za-z0-9]+`)

// identifier returns a name that HCL accepts.
func identifier(text string) string {
	name := strings.Trim(notInName.ReplaceAllString(text, "_"), "_")
	if name == "" || name[0] >= '0' && name[0] <= '9' {
		name = "x" + name
	}
	return name
}

// declare returns the block of a resource. The content is an expression.
func (d *Discovery) declare(one *declaration, host, content string) string {
	var text strings.Builder
	writeComments(&text, one.comments)
	fmt.Fprintf(&text, "resource %q %q {\n  host = %s\n", one.typeName, one.name, host)
	for _, name := range argumentOrder {
		value, ok := one.arguments[name]
		switch {
		case ok:
			fmt.Fprintf(&text, "  %s = %s\n", name, literal(value, false))
		case name != "content" || one.typeName != "file":
		case one.secret == "":
			fmt.Fprintf(&text, "  content = %s\n", content)
		case one.lineEnd:
			fmt.Fprintf(&text, "  content = \"${var.%s}\\n\"\n", one.variable())
		default:
			fmt.Fprintf(&text, "  content = var.%s\n", one.variable())
		}
	}
	for _, name := range one.settings {
		fmt.Fprintf(&text, "  %s = true\n", name)
	}
	if d.sought.Privileged {
		text.WriteString("  privileged = true\n")
	}
	if parent := one.parent; parent != nil {
		switch {
		case slices.Contains(d.declarations, parent):
			fmt.Fprintf(&text, "  depends_on = [%s]\n", parent.address())
		case strings.HasPrefix(host, "host.") && simpleAddress.MatchString(parent.managed):
			fmt.Fprintf(&text, "  depends_on = [%s]\n", parent.managed)
		}
	}
	text.WriteString("}\n")
	return text.String()
}

// simpleAddress is the one of a resource that is not in a module.
var simpleAddress = regexp.MustCompile(`^package\.[A-Za-z][A-Za-z0-9_-]*$`)

// declareVariable returns the variable that gives the content of a hidden file.
func (one *declaration) declareVariable() string {
	var text strings.Builder
	value := "Its value is the whole content of this file."
	if one.lineEnd {
		value = "Its value is the content of this file, without the last line break."
	}
	writeComments(&text, []string{"Hidden: " + one.secret + ".", value})
	fmt.Fprintf(&text, "variable %q {\n  description = %s\n  type = string\n  sensitive = true\n}\n",
		one.variable(), literal("Content of "+one.key+" on the machine.", false))
	return text.String()
}

func writeComments(text *strings.Builder, comments []string) {
	for _, comment := range comments {
		text.WriteString("# " + printable(comment) + "\n")
	}
}

// literal returns the expression of a text. One that has several lines can be
// written as a block, when nothing in it would be hard to see.
func literal(text string, block bool) string {
	odd := func(r rune) bool { return r != '\n' && r != '\t' && !unicode.IsPrint(r) }
	if !block || strings.Count(text, "\n") < 2 || !strings.HasSuffix(text, "\n") || strings.ContainsFunc(text, odd) {
		return quoted(text)
	}
	end := "EOT"
	for slices.ContainsFunc(strings.Split(text, "\n"), func(line string) bool { return strings.TrimSpace(line) == end }) {
		end += "_"
	}
	return "<<" + end + "\n" + strings.NewReplacer("${", "$${", "%{", "%%{").Replace(text) + end
}

func quoted(text string) string {
	var out strings.Builder
	out.WriteByte('"')
	runes := []rune(text)
	for i, r := range runes {
		switch {
		case r == '"' || r == '\\':
			out.WriteRune('\\')
			out.WriteRune(r)
		case r == '\n':
			out.WriteString(`\n`)
		case r == '\r':
			out.WriteString(`\r`)
		case r == '\t':
			out.WriteString(`\t`)
		case (r == '$' || r == '%') && i+1 < len(runes) && runes[i+1] == '{':
			// It is doubled, or a template would start.
			out.WriteString(string([]rune{r, r}))
		case unicode.IsPrint(r):
			out.WriteRune(r)
		case r > 0xFFFF:
			fmt.Fprintf(&out, `\U%08x`, r)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	out.WriteByte('"')
	return out.String()
}
