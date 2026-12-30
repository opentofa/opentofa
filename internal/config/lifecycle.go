// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/resource"
)

// lifecycleHeader is the block of a resource that tells what tofa does with its
// changes.
var lifecycleHeader = hcl.BlockHeaderSchema{Type: "lifecycle"}

// Ignored tells which arguments of a resource are only used to create its object, or
// which parts of them make no difference.
type Ignored struct {
	// All tells that every argument is.
	All bool
	// Arguments are the names of the arguments, with the part of their value when
	// only that one is ignored.
	Arguments []hcl.Traversal
	// Matches are the arguments of which a part is ignored.
	Matches []Matched
}

// Matched is an argument whose text is compared without what expressions match.
type Matched struct {
	Argument    string
	Expressions []string
	Range       hcl.Range
}

// lifecycle is what the lifecycle block of a resource tells.
type lifecycle struct {
	// ignored is nil when nothing is.
	ignored  *Ignored
	rules    Rules
	triggers []trigger
	conditions
}

// actionTrigger is the block that Terraform has for what tofa has in the actions.
const actionTrigger = "action_trigger"

// conditionsSchema is all that the lifecycle of a data source has.
var conditionsSchema = &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: precondition}, {Type: postcondition}}}

// decodeLifecycle reads the lifecycle blocks of a resource or of a data source.
func decodeLifecycle(blocks hcl.Blocks, data bool) (lifecycle, hcl.Diagnostics) {
	var settings lifecycle
	if len(blocks) == 0 {
		return settings, nil
	}
	if len(blocks) > 1 {
		return settings, hcl.Diagnostics{duplicate("The lifecycle of this resource", blocks[1].DefRange, blocks[0].DefRange)}
	}
	unsupported := func(name string, subject hcl.Range) *hcl.Diagnostic {
		return &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Unsupported setting",
			Detail:   fmt.Sprintf("The lifecycle of a resource only has ignore_changes, ignore_matches, prevent_destroy, create_before_destroy, destroy, replace_triggered_by, precondition and postcondition: tofa does not have %s.", name),
			Subject:  &subject,
		}
	}
	if data {
		content, diags := blocks[0].Body.Content(conditionsSchema)
		if diags.HasErrors() {
			return settings, append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Unsupported setting",
				Detail:   "The lifecycle of a data source only has precondition and postcondition blocks: it is read, and not managed.",
				Subject:  blocks[0].DefRange.Ptr(),
			})
		}
		settings.conditions, diags = decodeConditions(content.Blocks)
		return settings, diags
	}
	content, remain, diags := blocks[0].Body.PartialContent(&hcl.BodySchema{
		Attributes: []hcl.AttributeSchema{{Name: "ignore_changes"}, {Name: "ignore_matches"}, {Name: "prevent_destroy"}, {Name: "create_before_destroy"}, {Name: "destroy"}, {Name: "replace_triggered_by"}},
		Blocks:     append([]hcl.BlockHeaderSchema{{Type: actionTrigger}}, conditionsSchema.Blocks...),
	})
	for _, block := range content.Blocks.OfType(actionTrigger) {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Unsupported block",
			Detail:   "An action tells itself what triggers it: name this resource in the triggered_by of its action block, with on_delete = true for its removal. An action that comes before the resource goes in the depends_on of the resource.",
			Subject:  block.DefRange.Ptr(),
		})
	}
	others, otherDiags := remain.JustAttributes()
	diags = append(diags, otherDiags...)
	for _, other := range inFileOrder(others) {
		diags = append(diags, unsupported(other.Name, other.NameRange))
	}
	if diags.HasErrors() {
		return settings, diags
	}
	if attribute, ok := content.Attributes["prevent_destroy"]; ok {
		var valueDiags hcl.Diagnostics
		settings.rules.PreventDestroy, valueDiags = constantBool(attribute)
		diags = append(diags, valueDiags...)
	}
	if attribute, ok := content.Attributes["create_before_destroy"]; ok {
		var valueDiags hcl.Diagnostics
		settings.rules.CreateFirst, valueDiags = constantBool(attribute)
		diags = append(diags, valueDiags...)
	}
	if attribute, ok := content.Attributes["destroy"]; ok {
		destroy, valueDiags := constantBool(attribute)
		diags = append(diags, valueDiags...)
		settings.rules.Spared = !destroy
	}
	if attribute, ok := content.Attributes["replace_triggered_by"]; ok {
		var triggerDiags hcl.Diagnostics
		settings.triggers, triggerDiags = decodeTriggers(attribute.Expr)
		diags = append(diags, triggerDiags...)
	}
	var conditionDiags hcl.Diagnostics
	settings.conditions, conditionDiags = decodeConditions(content.Blocks)
	diags = append(diags, conditionDiags...)
	ignored := &Ignored{}
	if attribute, ok := content.Attributes["ignore_changes"]; ok {
		diags = append(diags, ignored.decodeChanges(attribute)...)
	}
	if attribute, ok := content.Attributes["ignore_matches"]; ok {
		diags = append(diags, ignored.decodeMatches(attribute)...)
	}
	if ignored.All || len(ignored.Arguments)+len(ignored.Matches) > 0 {
		settings.ignored = ignored
	}
	return settings, diags
}

// constantBool reads a setting that also counts for the instances that are no longer
// declared: it cannot depend on anything.
func constantBool(attribute *hcl.Attribute) (bool, hcl.Diagnostics) {
	value, diags := attribute.Expr.Value(nil)
	if !diags.HasErrors() {
		if converted, err := convert.Convert(value, cty.Bool); err == nil && converted.IsKnown() && !converted.IsNull() {
			return converted.True(), nil
		}
	}
	return false, hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Invalid " + attribute.Name,
		Detail:   "This is true or false, without any variable or function: it is read before anything has a value.",
		Subject:  attribute.Expr.Range().Ptr(),
	}}
}

// decodeChanges reads the arguments whose changes are ignored.
func (i *Ignored) decodeChanges(attribute *hcl.Attribute) (diags hcl.Diagnostics) {
	if hcl.ExprAsKeyword(attribute.Expr) == "all" {
		i.All = true
		return nil
	}
	const expected = `This is a list of names of arguments, without quotes, such as [content, mode], or the word all. It has no variable and no other expression.`
	items, listDiags := hcl.ExprList(attribute.Expr)
	if listDiags.HasErrors() {
		return hcl.Diagnostics{wrongIgnored(expected, attribute.Expr.Range())}
	}
	seen := map[string]bool{}
	for _, item := range items {
		argument, itemDiags := hcl.AbsTraversalForExpr(item)
		if itemDiags.HasErrors() {
			diags = append(diags, wrongIgnored(expected, item.Range()))
			continue
		}
		text := traversalText(argument)
		if seen[text] {
			diags = append(diags, wrongIgnored("This argument is already in the list.", item.Range()))
			continue
		}
		seen[text] = true
		i.Arguments = append(i.Arguments, argument)
	}
	return diags
}

// decodeMatches reads the expressions of the parts of arguments that are ignored.
// It comes after the arguments that are ignored as a whole.
func (i *Ignored) decodeMatches(attribute *hcl.Attribute) (diags hcl.Diagnostics) {
	const expected = `This gives to names of arguments a list of regular expressions, such as { content = ["# updated .*"] }. It has no variable and no function, and no word such as all.`
	pairs, mapDiags := hcl.ExprMap(attribute.Expr)
	if mapDiags.HasErrors() {
		return hcl.Diagnostics{wrongMatches(expected, attribute.Expr.Range())}
	}
	seen := map[string]bool{}
	for _, pair := range pairs {
		name, ok := constantText(pair.Key)
		if !ok {
			diags = append(diags, wrongMatches(expected, pair.Key.Range()))
			continue
		}
		wrong := func(subject hcl.Range, detail string, values ...any) {
			diags = append(diags, wrongMatches(fmt.Sprintf(detail, values...), subject))
		}
		switch {
		case seen[name]:
			wrong(pair.Key.Range(), "The argument %q is already there: write all its expressions in one list.", name)
			continue
		case i.All || slices.ContainsFunc(i.Arguments, func(argument hcl.Traversal) bool { return argument.RootName() == name }):
			wrong(pair.Key.Range(), "ignore_changes already ignores the whole argument %q: keep it in one of the two.", name)
			continue
		}
		seen[name] = true
		items, listDiags := hcl.ExprList(pair.Value)
		if listDiags.HasErrors() {
			wrong(pair.Value.Range(), "%s", expected)
			continue
		}
		if len(items) == 0 {
			wrong(pair.Value.Range(), "The list of %q is empty: write an expression in it, or remove the argument.", name)
			continue
		}
		matched := Matched{Argument: name, Range: pair.Key.Range()}
		for _, item := range items {
			text, ok := constantText(item)
			if !ok {
				wrong(item.Range(), "%s", expected)
				continue
			}
			if _, err := resource.NewEraser([]string{text}); err != nil {
				wrong(item.Range(), "The expression %q cannot be used: %s. It is a regular expression of the syntax RE2, that matches one character or more, and whose \\ is written \\\\ between quotes.", text, err)
				continue
			}
			matched.Expressions = append(matched.Expressions, text)
		}
		i.Matches = append(i.Matches, matched)
	}
	return diags
}

// constantText returns the text of an expression that has no variable, or false.
func constantText(expr hcl.Expression) (string, bool) {
	value, diags := expr.Value(nil)
	if diags.HasErrors() || value.IsNull() || !value.IsKnown() || value.Type() != cty.String {
		return "", false
	}
	return value.AsString(), true
}

func wrongMatches(detail string, subject hcl.Range) *hcl.Diagnostic {
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Invalid ignore_matches", Detail: detail, Subject: &subject}
}

// Wrong reports an argument of which no part can be ignored.
func (m Matched) Wrong(detail string) *hcl.Diagnostic { return wrongMatches(detail, m.Range) }

func wrongIgnored(detail string, subject hcl.Range) *hcl.Diagnostic {
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Invalid ignore_changes", Detail: detail, Subject: &subject}
}

// WrongArgument reports an argument that cannot be ignored.
func WrongArgument(argument hcl.Traversal, detail string) *hcl.Diagnostic {
	if argument.RootName() == "all" {
		detail += " To ignore every argument, write ignore_changes = all, without brackets."
	}
	return wrongIgnored(detail, argument.SourceRange())
}

// keptParts returns the parts of the object of a provider that are ignored.
func keptParts(block *Resource, schema *provider.Schema) (provider.Ignored, hcl.Diagnostics) {
	var keeps provider.Ignored
	if block.Ignored == nil {
		return keeps, nil
	}
	keeps.All = block.Ignored.All
	var diags hcl.Diagnostics
	for _, argument := range block.Ignored.Arguments {
		path, computed, err := schema.Path(argument)
		switch {
		case err != nil:
			diags = append(diags, WrongArgument(argument, fmt.Sprintf("In a resource %q, %s.", block.Type, err)))
		case computed:
			subject := argument.SourceRange()
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagWarning,
				Summary:  "Useless ignore_changes",
				Detail:   fmt.Sprintf("Only the provider gives a value to %s: ignoring its changes has no effect.", provider.PathText(path)),
				Subject:  &subject,
			})
		default:
			keeps.Paths = append(keeps.Paths, path)
		}
	}
	for _, one := range block.Ignored.Matches {
		attribute, ok := schema.Attributes[one.Argument]
		_, isBlock := schema.Blocks[one.Argument]
		switch {
		case !ok && !isBlock:
			diags = append(diags, one.Wrong(fmt.Sprintf("A resource %q has no argument %q.", block.Type, one.Argument)))
			continue
		case isBlock || attribute.Nested != nil || attribute.Type != cty.String:
			diags = append(diags, one.Wrong(fmt.Sprintf("The argument %q is not a text: ignore_changes = [%[1]s] ignores it as a whole.", one.Argument)))
			continue
		case attribute.Computed && !attribute.Optional:
			diags = append(diags, one.Wrong(fmt.Sprintf("Only the provider gives a value to %q: there is nothing to ignore.", one.Argument)))
			continue
		}
		eraser, err := resource.NewEraser(one.Expressions)
		if err != nil {
			diags = append(diags, one.Wrong(err.Error()+"."))
			continue
		}
		if keeps.Erase == nil {
			keeps.Erase = map[string]func(string) string{}
		}
		keeps.Erase[one.Argument] = eraser.Erase
	}
	return keeps, diags
}

func inFileOrder(attributes hcl.Attributes) []*hcl.Attribute {
	var list []*hcl.Attribute
	for _, attribute := range attributes {
		list = append(list, attribute)
	}
	slices.SortFunc(list, func(a, b *hcl.Attribute) int { return a.Range.Start.Byte - b.Range.Start.Byte })
	return list
}

// traversalText writes a reference in one way: a.b is also a["b"].
func traversalText(reference hcl.Traversal) string {
	path := cty.GetAttrPath(reference.RootName())
	for _, step := range reference[1:] {
		switch step := step.(type) {
		case hcl.TraverseAttr:
			path = path.IndexString(step.Name)
		case hcl.TraverseIndex:
			path = path.Index(step.Key)
		}
	}
	return provider.PathText(path)
}

// noLifecycle refuses the lifecycle of a block that has none.
func noLifecycle(block *hcl.Block) hcl.Diagnostics {
	content, _, _ := block.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{lifecycleHeader}})
	if len(content.Blocks) == 0 {
		return nil
	}
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Unsupported block",
		Detail:   fmt.Sprintf("Only a resource, a data source or a host has a lifecycle, not a block %q.", block.Type),
		Subject:  &content.Blocks[0].DefRange,
	}}
}
