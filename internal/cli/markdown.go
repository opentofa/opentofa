// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/opentofa/opentofa/internal/config"
)

// markdown writes the documentation of a module in Markdown.
func markdown(docs *config.Docs) string {
	var text strings.Builder
	section := func(title, body string) {
		if text.Len() > 0 {
			text.WriteString("\n")
		}
		text.WriteString(title + strings.TrimRight(body, "\n") + "\n")
	}
	if docs.Header != "" {
		section("", prose(docs.Header))
	}

	if len(docs.Variables) == 0 {
		section("## Variables\n\n", "None.")
	} else {
		body := "| Name | Description | Type | Default |\n| --- | --- | --- | --- |\n"
		var checks string
		for _, variable := range docs.Variables {
			value := code(variable.Default)
			switch {
			case variable.Required:
				value = "*required*"
			case variable.Sensitive:
				value = "*not shown*"
			}
			body += row(code(variable.Name), described(variable.Description, variable.Sensitive), code(variable.Type), value)
			for _, check := range variable.Checks {
				checks += "- " + code(variable.Name) + ": " + checked(check) + "\n"
			}
		}
		if checks != "" {
			body += "\nA wrong value is refused, with one of these messages:\n\n" + checks
		}
		section("## Variables\n\n", body)
	}

	if len(docs.Outputs) == 0 {
		section("## Outputs\n\n", "None.")
	} else {
		body := "| Name | Description |\n| --- | --- |\n"
		for _, output := range docs.Outputs {
			body += row(code(output.Name), described(output.Description, output.Sensitive))
		}
		section("## Outputs\n\n", body)
	}

	if len(docs.Actions) > 0 {
		prefix, intro := "module.NAME.", "`NAME` is the name of the `module` block that calls this module.\n\n"
		if docs.HasHosts {
			prefix, intro = "", ""
		}
		body := intro + "| Command | Also done after a change of |\n| --- | --- |\n"
		for _, action := range docs.Actions {
			address := prefix + action.Address
			if strings.Contains(address, "[") {
				// The shell would read the brackets and the quotes.
				address = "'" + address + "'"
			}
			triggers := make([]string, len(action.Triggers))
			for i, trigger := range action.Triggers {
				triggers[i] = code(trigger)
			}
			after := strings.Join(triggers, ", ")
			if after == "" {
				after = "nothing: only on demand"
			}
			body += row(code("tofa run "+address), after)
		}
		section("## Actions\n\n", body)
	}

	types := func(title string, list []string) {
		names := make([]string, len(list))
		for i, name := range list {
			names[i] = code(name)
		}
		if len(names) > 0 {
			section(title, strings.Join(names, ", "))
		}
	}
	types("## Types of resources\n\n", docs.Resources)
	types("## Types of data sources\n\n", docs.Data)
	sources := func(title string, list []config.SourceDocs) {
		var body string
		for _, one := range list {
			body += "- " + code(one.Name) + ", from " + code(one.Source)
			if one.Version != "" {
				body += ", version " + code(one.Version)
			}
			body += "\n"
		}
		if body != "" {
			section(title, body)
		}
	}
	sources("## Providers\n\n", docs.Providers)
	sources("## Modules it calls\n\n", docs.Modules)
	return text.String()
}

func row(cells ...string) string { return "| " + strings.Join(cells, " | ") + " |\n" }

// described returns the description of a variable or of an output, on one line.
func described(description string, sensitive bool) string {
	text := prose(strings.Join(strings.Fields(description), " "))
	if sensitive {
		text = strings.TrimSpace(text + " *Sensitive.*")
	}
	return text
}

func checked(check config.CheckDocs) string {
	switch {
	case check.Message != "":
		return prose(strings.Join(strings.Fields(check.Message), " "))
	case check.Condition != "":
		return code(check.Condition) + " must be true"
	default:
		return "a condition without a message"
	}
}

// code writes a text of one line as code, also in a table.
func code(text string) string {
	if !strings.ContainsAny(text, "`|") {
		return "`" + text + "`"
	}
	// In a table, a backslash before a pipe has no form between backticks.
	var escaped strings.Builder
	for _, r := range text {
		if r <= unicode.MaxASCII && (unicode.IsPunct(r) || unicode.IsSymbol(r)) {
			fmt.Fprintf(&escaped, "&#%d;", r)
		} else {
			escaped.WriteRune(r)
		}
	}
	return "<code>" + escaped.String() + "</code>"
}

// prose writes a text so that it reads as it is written in the files. Only its
// pairs of backticks make code.
func prose(text string) string {
	parts := strings.Split(text, "`")
	pairs := len(parts)%2 == 1
	for i := 1; i < len(parts); i += 2 {
		pairs = pairs && strings.TrimSpace(parts[i]) != "" && !strings.Contains(parts[i], "\n")
	}
	if !pairs {
		return escape(text)
	}
	for i := range parts {
		if i%2 == 1 {
			parts[i] = code(parts[i])
		} else {
			parts[i] = escape(parts[i])
		}
	}
	return strings.Join(parts, "")
}

// escape escapes what has a meaning in Markdown. A star between spaces and an
// underscore in a word have none.
func escape(text string) string {
	runes := []rune(text)
	at := func(i int) rune {
		if i < 0 || i >= len(runes) {
			return ' '
		}
		return runes[i]
	}
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	var escaped strings.Builder
	for i, r := range runes {
		before, after := at(i-1), at(i+1)
		special := strings.ContainsRune("\\`<>[]|~", r) ||
			r == '*' && (!unicode.IsSpace(before) || !unicode.IsSpace(after)) ||
			r == '_' && (!word(before) || !word(after)) ||
			r == '&' && (word(after) || after == '#')
		if special {
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(r)
	}
	return escaped.String()
}
