// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/opentofa/opentofa/internal/config"
)

const (
	hiddenValue = "(sensitive)"
	laterValue  = "(known after apply)"
)

// showDeferred shows the arguments of a resource whose values are not all
// known.
func (c *Change) showDeferred(text *strings.Builder) {
	declared := c.declaredValues()
	if c.Recorded != nil && !c.deferred.placed {
		text.WriteString("  may become another object: the one it was is then deleted\n")
	}
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		value := declared[name]
		if config.IsSensitive(value) && !c.reveals {
			fmt.Fprintf(text, "  %s: %s\n", name, hiddenValue)
			continue
		}
		value, _ = value.UnmarkDeep()
		if !value.IsNull() {
			showValue(text, name, valueText(value))
		}
	}
}

func (c *Change) showObject(text *strings.Builder) {
	o := c.object
	where := ""
	if host := o.hostName(); host != "" {
		where = " on " + host
	}
	fmt.Fprintf(text, "%s%s: %s\n", c.Address, where, o.action)
	c.showSystem(text)
	if o.recorded != nil {
		if o.found.Value.IsNull() {
			text.WriteString("  drift: deleted outside of tofa\n")
		} else if !o.found.Value.RawEquals(o.former()) {
			text.WriteString("  drift: changed outside of tofa\n")
			o.showDifference(text, c.reveals, "  ", o.former(), o.found.Value)
		}
	}
	switch o.action {
	case Create:
		if o.planned == nil {
			text.WriteString("  planned once its provider is configured: its settings are known after apply\n")
		}
		o.showNew(text, c.reveals)
	case Update:
		o.showDifference(text, c.reveals, "", o.found.Value, o.planned.Value)
	case Replace:
		done := "deleted and made again"
		if c.rules.Spared {
			done = "left as it is, as destroy = false tells, and another one is made"
		}
		if c.formerChange != nil {
			done = "replaced: " + c.showFirst()
		}
		if o.recorded.Unfinished {
			fmt.Fprintf(text, "  its creation failed: it is %s\n", done)
		} else {
			fmt.Fprintf(text, "  %s, %s\n", done, why(o.asked, o.causes, ": "))
		}
		o.showDifference(text, c.reveals, "", o.found.Value, o.planned.Value)
	case Delete:
		text.WriteString("  will be deleted")
		if id := o.id(); id != "" {
			text.WriteString(": " + id)
		}
		text.WriteString("\n")
	case Forget:
		c.showForgotten(text)
	case Refresh:
		text.WriteString("  only the state changes\n")
	}
	text.WriteString("\n")
}

// Spares tells whether the object of a change stays although nothing manages it any more.
func (c *Change) Spares() bool { return c.rules.Spared }

// showForgotten tells why an object is only removed from the state.
func (c *Change) showForgotten(text *strings.Builder) {
	if c.rules.Spared {
		text.WriteString("  not deleted, as destroy = false tells: only the state changes\n")
		return
	}
	text.WriteString("  only the state changes\n")
}

// id returns the ID that the provider gives to an object that was found, empty
// when there is none to show.
func (o *object) id() string {
	if !o.found.Value.Type().HasAttribute("id") || slices.Contains(o.sensitive, "id") {
		return ""
	}
	id := o.found.Value.GetAttr("id")
	if id.IsNull() {
		return ""
	}
	return printable(valueText(id))
}

// showNew shows the attributes of an object to create.
func (o *object) showNew(text *strings.Builder, reveals bool) {
	value := o.declared
	if o.planned != nil {
		value = o.planned.Value
	}
	for _, name := range slices.Sorted(maps.Keys(value.Type().AttributeTypes())) {
		one := value.GetAttr(name)
		switch {
		case one.IsNull() || one.IsKnown() && one.CanIterateElements() && one.LengthInt() == 0:
		case !reveals && slices.Contains(o.sensitive, name):
			fmt.Fprintf(text, "  %s: %s\n", name, hiddenValue)
		default:
			showValue(text, name, valueText(one))
		}
	}
}

// showDifference shows the attributes that are not the same in two values.
func (o *object) showDifference(text *strings.Builder, reveals bool, indent string, from, to cty.Value) {
	for _, name := range slices.Sorted(maps.Keys(to.Type().AttributeTypes())) {
		before, after := from.GetAttr(name), to.GetAttr(name)
		if before.RawEquals(after) {
			continue
		}
		// What was sensitive stays so.
		if !reveals && slices.Contains(o.hidden(), name) {
			fmt.Fprintf(text, "  %s%s: %s -> %s\n", indent, name, hiddenValue, hiddenValue)
			continue
		}
		old, now := valueText(before), valueText(after)
		if !after.IsKnown() && strings.Contains(old, "\n") {
			old = fmt.Sprintf("(%d bytes)", len(old))
		}
		if strings.Contains(old, "\n") || strings.Contains(now, "\n") {
			fmt.Fprintf(text, "  %s%s:\n", indent, name)
			(&Change{}).showContent(text, "found", "declared", []byte(old+"\n"), []byte(now+"\n"))
			continue
		}
		fmt.Fprintf(text, "  %s%s: %s -> %s\n", indent, name, printable(old), printable(now))
	}
}

// valueText writes a value without marks. A text is written as it is.
func valueText(value cty.Value) string {
	if value.IsKnown() && !value.IsNull() && value.Type() == cty.String {
		return value.AsString()
	}
	return insideText(value)
}

func insideText(value cty.Value) string {
	ty := value.Type()
	switch {
	case !value.IsKnown():
		return laterValue
	case value.IsNull():
		return "null"
	case ty == cty.String:
		return fmt.Sprintf("%q", value.AsString())
	case ty.IsPrimitiveType():
		text, err := convert.Convert(value, cty.String)
		if err != nil {
			return "?"
		}
		return text.AsString()
	case ty.IsObjectType() || ty.IsMapType():
		var parts []string
		all := value.AsValueMap()
		for _, name := range slices.Sorted(maps.Keys(all)) {
			if !all[name].IsNull() {
				parts = append(parts, name+" = "+insideText(all[name]))
			}
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case value.CanIterateElements():
		var parts []string
		for _, one := range value.AsValueSlice() {
			parts = append(parts, insideText(one))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return "?"
}
