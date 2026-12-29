// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// Docs is what the files of a directory tell to those who use it. The lists
// are in the order of the files, sorted by name, then of the declarations.
type Docs struct {
	// Files holds the parsed files by path, to show the source of a
	// diagnostic.
	Files map[string]*hcl.File
	// Header is the first comment of main.hcl, without its license.
	Header    string
	Variables []VariableDocs
	Outputs   []*Output
	Actions   []ActionDocs
	// Resources holds the types of the resources, sorted.
	Resources []string
	// Providers and Modules hold what the directory itself uses, not what the
	// modules it calls use.
	Providers []SourceDocs
	Modules   []SourceDocs
	// HasHosts tells that the directory declares hosts: it is not a module that
	// others call.
	HasHosts bool
}

// VariableDocs describes a variable.
type VariableDocs struct {
	Name, Description string
	// Type and Default are written in HCL, on one line. A default is empty when
	// the variable is required, or when it is sensitive.
	Type, Default       string
	Required, Sensitive bool
	Checks              []CheckDocs
}

// CheckDocs describes a validation: its message, or else its condition. Both
// are empty when the condition may hold a secret.
type CheckDocs struct{ Message, Condition string }

// ActionDocs describes an action.
type ActionDocs struct {
	// Address is the one in its module. Its key is KEY or INDEX when the block is
	// repeated.
	Address string
	// Triggers are the elements of triggered_by, as written.
	Triggers []string
}

// SourceDocs names something and tells where it comes from.
type SourceDocs struct{ Name, Source string }

// ReadDocs reads what a directory tells to those who use it, usually a module.
// It resolves no reference: the variables need no value, no provider is
// started and the modules that it calls are not read. The result is never nil:
// its files give the source of the diagnostics.
func ReadDocs(dir string) (*Docs, hcl.Diagnostics) {
	config, diags := read(newReader(), dir)
	docs := &Docs{Files: config.Files, HasHosts: len(config.Hosts) > 0}
	if diags.HasErrors() {
		return docs, docs.withoutSecrets(diags)
	}
	types := map[string]bool{}
	for _, path := range slices.Sorted(maps.Keys(config.Files)) {
		file := config.Files[path]
		if filepath.Base(path) == "main"+Extension {
			docs.Header = header(file.Bytes, path)
		}
		for _, block := range blocksOf(file) {
			switch block.Type {
			case "variable":
				docs.Variables = append(docs.Variables, describeVariable(config.Variables[block.Labels[0]], block, file.Bytes))
			case "output":
				docs.Outputs = append(docs.Outputs, config.Outputs[block.Labels[0]])
			case "action":
				docs.Actions = append(docs.Actions, describeAction(block, file.Bytes))
			case "resource":
				types[block.Labels[0]] = true
			case "module":
				docs.Modules = append(docs.Modules, SourceDocs{block.Labels[0], config.Modules[block.Labels[0]].Source})
			case "providers":
				for _, attribute := range inOrder(block.Body.Attributes) {
					source, _ := sourcePath(attribute.Expr)
					docs.Providers = append(docs.Providers, SourceDocs{attribute.Name, source})
				}
			}
		}
	}
	docs.Resources = slices.Sorted(maps.Keys(types))
	if docs.Header == "" && !docs.HasHosts && len(docs.Variables)+len(docs.Outputs)+len(docs.Actions)+len(docs.Resources)+len(docs.Providers)+len(docs.Modules) == 0 {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Nothing to document",
			Detail:   "The files of the directory " + dir + " declare nothing that its users see.",
		})
	}
	return docs, diags
}

func blocksOf(file *hcl.File) hclsyntax.Blocks {
	if body, ok := file.Body.(*hclsyntax.Body); ok {
		return body.Blocks
	}
	return nil
}

func inOrder(attributes hclsyntax.Attributes) []*hclsyntax.Attribute {
	return slices.SortedFunc(maps.Values(attributes), func(a, b *hclsyntax.Attribute) int {
		return a.SrcRange.Start.Byte - b.SrcRange.Start.Byte
	})
}

// withoutSecrets removes the source of the diagnostics on the sensitive
// variables, which may show their default. Their position goes to the text.
func (d *Docs) withoutSecrets(diags hcl.Diagnostics) hcl.Diagnostics {
	for _, diagnostic := range diags {
		if diagnostic.Subject == nil || d.Files[diagnostic.Subject.Filename] == nil {
			continue
		}
		for _, block := range blocksOf(d.Files[diagnostic.Subject.Filename]) {
			attribute, ok := block.Body.Attributes["sensitive"]
			if block.Type != "variable" || !ok || !block.Range().Overlaps(*diagnostic.Subject) {
				continue
			}
			if value, valueDiags := attribute.Expr.Value(nil); !valueDiags.HasErrors() && value.RawEquals(cty.False) {
				continue
			}
			diagnostic.Detail = fmt.Sprintf("At %s, in a sensitive variable: %s", diagnostic.Subject, diagnostic.Detail)
			diagnostic.Subject, diagnostic.Context = nil, nil
			break
		}
	}
	return diags
}

func describeVariable(variable *Variable, block *hclsyntax.Block, source []byte) VariableDocs {
	described := VariableDocs{
		Name:        variable.Name,
		Description: variable.Description,
		Type:        "any",
		Required:    true,
		Sensitive:   variable.Sensitive,
	}
	if attribute, ok := block.Body.Attributes["type"]; ok {
		described.Type = oneLine(attribute.Expr, source, variable.Sensitive)
	}
	if attribute, ok := block.Body.Attributes["default"]; ok {
		described.Required = false
		if !variable.Sensitive {
			described.Default = oneLine(attribute.Expr, source, false)
		}
	}
	for _, inner := range block.Body.Blocks {
		var check CheckDocs
		if attribute, ok := inner.Body.Attributes["error_message"]; ok {
			check.Message = textOf(attribute.Expr, source)
		} else if !variable.Sensitive {
			check.Condition = asWritten(inner.Body.Attributes["condition"].Expr, source)
		}
		described.Checks = append(described.Checks, check)
	}
	return described
}

func describeAction(block *hclsyntax.Block, source []byte) ActionDocs {
	described := ActionDocs{Address: "action." + block.Labels[0] + "." + block.Labels[1]}
	if _, ok := block.Body.Attributes["for_each"]; ok {
		described.Address += `["KEY"]`
	} else if _, ok := block.Body.Attributes["count"]; ok {
		described.Address += "[INDEX]"
	}
	if attribute, ok := block.Body.Attributes["triggered_by"]; ok {
		if list, ok := attribute.Expr.(*hclsyntax.TupleConsExpr); ok {
			for _, one := range list.Exprs {
				described.Triggers = append(described.Triggers, asWritten(one, source))
			}
		} else {
			described.Triggers = []string{asWritten(attribute.Expr, source)}
		}
	}
	return described
}

// asWritten returns the source of an expression, on one line.
func asWritten(expr hcl.Expression, source []byte) string {
	return strings.Join(strings.Fields(string(expr.Range().SliceBytes(source))), " ")
}

// oneLine writes a type or a constant on one line, in the order of its source
// and without its comments. The defaults of the optional attributes can be
// hidden.
func oneLine(expr hclsyntax.Expression, source []byte, hidden bool) string {
	list := func(all []hclsyntax.Expression) string {
		var parts []string
		for _, one := range all {
			parts = append(parts, oneLine(one, source, hidden))
		}
		return strings.Join(parts, ", ")
	}
	switch expr := expr.(type) {
	case *hclsyntax.ObjectConsExpr:
		if len(expr.Items) == 0 {
			return "{}"
		}
		var parts []string
		for _, item := range expr.Items {
			parts = append(parts, asWritten(item.KeyExpr, source)+" = "+oneLine(item.ValueExpr, source, hidden))
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case *hclsyntax.TupleConsExpr:
		return "[" + list(expr.Exprs) + "]"
	case *hclsyntax.FunctionCallExpr:
		if hidden && expr.Name == "optional" && len(expr.Args) == 2 {
			return "optional(" + oneLine(expr.Args[0], source, hidden) + ", ...)"
		}
		return expr.Name + "(" + list(expr.Args) + ")"
	case *hclsyntax.LiteralValueExpr:
		return asWritten(expr, source)
	}
	if value, diags := expr.Value(nil); !diags.HasErrors() && value.Type().IsPrimitiveType() {
		return string(hclwrite.TokensForValue(value).Bytes())
	}
	return asWritten(expr, source)
}

// textOf returns the text of a message, where what depends on a value stays an
// expression.
func textOf(expr hclsyntax.Expression, source []byte) string {
	template, ok := expr.(*hclsyntax.TemplateExpr)
	if !ok {
		return asWritten(expr, source)
	}
	var text strings.Builder
	for _, part := range template.Parts {
		switch part := part.(type) {
		case *hclsyntax.LiteralValueExpr:
			if part.Val.Type() == cty.String {
				text.WriteString(part.Val.AsString())
				continue
			}
		case *hclsyntax.ConditionalExpr, *hclsyntax.TemplateJoinExpr:
			// These may be directives, whose source is not only an expression.
			return asWritten(expr, source)
		}
		text.WriteString("${" + asWritten(part, source) + "}")
	}
	return text.String()
}

// license matches the lines of a comment that only give the license.
var license = regexp.MustCompile(`^(SPDX-|Copyright (\(c\)|©|[0-9]{4}))`)

// header returns the first comment that comes before any declaration, without
// the lines of the license. A blank line ends it.
func header(source []byte, path string) string {
	tokens, _ := hclsyntax.LexConfig(source, path, hcl.InitialPos)
	var lines []string
	next := 0
	for _, token := range tokens {
		if token.Type == hclsyntax.TokenNewline {
			continue
		}
		if token.Type != hclsyntax.TokenComment {
			break
		}
		text := strings.TrimSpace(strings.Join(lines, "\n"))
		if token.Range.Start.Line > next && text != "" {
			break
		}
		for _, line := range commentLines(string(token.Bytes)) {
			if !license.MatchString(line) {
				lines = append(lines, line)
			}
		}
		// The end of a line is in the comment that it ends.
		next = token.Range.End.Line
		if token.Range.End.Column > 1 {
			next++
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// commentLines returns the lines of a comment without what makes it one.
func commentLines(comment string) []string {
	block := strings.HasPrefix(comment, "/*")
	if block {
		comment = strings.TrimSuffix(strings.TrimLeft(comment[1:], "*"), "*/")
	}
	var lines []string
	for line := range strings.Lines(comment) {
		line = strings.TrimRight(line, " \t\r\n")
		if block {
			line = strings.TrimPrefix(strings.TrimLeft(line, " \t"), "*")
		} else {
			line = strings.TrimPrefix(strings.TrimPrefix(line, "#"), "//")
		}
		lines = append(lines, strings.TrimPrefix(line, " "))
	}
	return lines
}
