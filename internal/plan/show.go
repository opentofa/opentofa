// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	udiff "github.com/aymanbagabas/go-udiff"

	"github.com/opentofa/opentofa/internal/resource"
)

// maxDiff is the size of the largest content that is compared line by line.
const maxDiff = 256 * 1024

// Show writes the changes of the plan and of the outputs, then how many
// changes there are of each kind.
func (p *Plan) Show(w io.Writer) error { return p.show(w, false) }

// ShowAll is Show with the sensitive values too.
func (p *Plan) ShowAll(w io.Writer) error { return p.show(w, true) }

func (p *Plan) show(w io.Writer, reveals bool) error {
	var text strings.Builder
	for _, change := range p.Changes {
		change.reveals = reveals
		if change.Action != None || change.unanswered != nil {
			change.show(&text)
		}
	}
	p.showAside(&text)
	if err := p.showOutputs(&text, reveals); err != nil {
		return err
	}
	p.showConditions(&text)
	p.showWaves(&text)
	p.showGone(&text)
	text.WriteString(p.summary())
	text.WriteString(p.store.Notice())
	_, err := io.WriteString(w, text.String())
	return err
}

// Summary tells how many changes of each kind there are.
func (p *Plan) Summary() string { return p.countChanges() }

func (p *Plan) summary() string {
	text := p.countChanges() + p.countAside() + p.countLeft()
	if p.options.NoRefresh {
		text += "The state was taken for what is there, with -refresh=false: what changed outside of tofa is not shown.\n"
	}
	return text
}

func (p *Plan) countChanges() string {
	if p.Empty() && len(p.aside) > 0 {
		return "Nothing to do on the machines that can be reached.\n"
	}
	if p.Empty() && p.options.RefreshOnly {
		return "No changes: the state has what is there.\n"
	}
	if p.Empty() && p.options.Choice.hasTargets() {
		return "No changes: what is chosen matches the configuration.\n"
	}
	if p.Empty() && p.options.Choice != nil {
		return "No changes: the chosen machines match the configuration.\n"
	}
	if p.Empty() {
		return "No changes: the machines match the configuration.\n"
	}
	counts := map[Action]int{}
	for _, change := range p.Changes {
		counts[change.Action]++
	}
	var parts []string
	for _, action := range []Action{Create, Update, Replace, Delete, Refresh, Rename, Adopt, Forget, Run} {
		if counts[action] > 0 {
			parts = append(parts, fmt.Sprintf("%d to %s", counts[action], action))
		}
	}
	if len(parts) == 0 {
		return "Plan: only the outputs change.\n"
	}
	return "Plan: " + strings.Join(parts, ", ") + p.summaryOfErased() + p.summaryOfRestarts() + ".\n"
}

func (c *Change) show(text *strings.Builder) {
	if c.object != nil {
		c.showObject(text)
		return
	}
	action := string(c.Action)
	if c.unanswered != nil && c.Action == None {
		action = "to check"
	}
	fmt.Fprintf(text, "%s on %s: %s\n", c.Address, c.Host, action)
	if c.unanswered != nil && c.onlyRecords {
		fmt.Fprintf(text, "  %s\n  the state stays as it is\n", printable(c.unanswered.Error()))
	} else if c.unanswered != nil {
		fmt.Fprintf(text, "  %s\n  the apply looks again, and only does it if it is not done\n", printable(c.unanswered.Error()))
	}
	c.showSystem(text)
	if c.Actual.Loses() != "" {
		fmt.Fprintf(text, "  ERASES %s\n", c.erased())
	}
	if c.Former != "" {
		fmt.Fprintf(text, "  was %s\n", c.Former)
	}
	if c.Drifted {
		c.showDrift(text)
	}
	switch {
	case c.unprotected && c.Action == Run:
		text.WriteString("  not undone if it cuts the access to the machine: no change to undo\n")
	case c.rollback > 0 && (c.triggers() || c.Action == Run):
		fmt.Fprintf(text, "  undone if the machine cannot be reached again within %d seconds\n", c.rollback)
	}
	if c.checksHealth() && c.Action == Run {
		c.showHealth(text)
		text.WriteString("\n")
		return
	}
	switch c.Action {
	case Create:
		c.showDifference(text, nil, c.Desired)
	case Update:
		if len(c.replacedBy) > 0 || c.asked != "" {
			fmt.Fprintf(text, "  deleted and made again if it is there, %s\n", why(c.asked, c.replacedBy, ": "))
		}
		if c.Recorded == nil && c.overwrites() {
			text.WriteString("  already exists: it will be overwritten\n")
		}
		c.showDifference(text, c.Actual, c.Desired)
	case Replace:
		if c.inPlace {
			fmt.Fprintf(text, "  deleted and made again, %s\n", why(c.asked, c.replacedBy, ": "))
		} else if c.Previous != nil {
			fmt.Fprintf(text, "  %s on %s will be deleted\n", printable(c.Previous.Attributes[c.kind.Key()]), c.Recorded.Host)
			showBrought(text, c.Previous)
			c.showNotPurged(text)
			c.showPurge(text)
		}
		if c.formerChange != nil {
			fmt.Fprintf(text, "  %s\n", c.showFirst())
			c.showNotPurged(text)
		}
		if c.rules.Spared {
			fmt.Fprintf(text, "  %s on %s is left as it is, as destroy = false tells\n", printable(c.Recorded.Attributes[c.kind.Key()]), c.Recorded.Host)
		}
		if c.Actual != nil && !c.inPlace && c.overwrites() {
			text.WriteString("  the new one already exists: it will be overwritten\n")
		}
		c.showDifference(text, c.Actual, c.Desired)
	case Delete:
		if c.Actual == nil {
			fmt.Fprintf(text, "  %s will be deleted if another object is made\n", printable(c.Recorded.Attributes[c.kind.Key()]))
			break
		}
		done := "deleted"
		if c.at.typeName == "service" {
			done = "stopped and disabled"
		}
		if c.purges() {
			done = "purged"
		}
		fmt.Fprintf(text, "  %s will be %s\n", printable(c.Actual.Attributes[c.kind.Key()]), done)
		showBrought(text, c.Actual)
		c.showPurge(text)
	case Run:
		if len(c.causes) > 0 {
			fmt.Fprintf(text, "  after the change of %s\n", strings.Join(c.causes, ", "))
		}
		if len(c.removals) > 0 {
			fmt.Fprintf(text, "  after the removal of %s\n", strings.Join(c.removals, ", "))
		}
		if len(c.causes)+len(c.removals) == 0 && c.pending {
			text.WriteString("  still to do since the last apply\n")
		}
		c.showDifference(text, nil, c.Desired)
	case Rename:
		text.WriteString("  only the state changes\n")
	case Refresh:
		switch {
		case c.onlyRecords:
			text.WriteString("  only the state changes\n")
		case c.operation != nil && c.onDelete:
			c.showDifference(text, nil, c.Desired)
			fmt.Fprintf(text, "  for the removal of %s: only the state changes now\n", strings.Join(c.operation.Triggers, ", "))
		case c.operation != nil:
			text.WriteString("  no longer done after a removal: only the state changes\n")
		case c.optionsChanged:
			c.showOptions(text)
			text.WriteString("  for the next changes: only the state changes now\n")
		default:
			text.WriteString("  not declared: only the state changes\n")
		}
	case Adopt:
		switch {
		case c.createOnly:
			text.WriteString("  already exists: it is left as it is, only the state changes\n")
		case c.keeps || len(c.matched) > 0:
			fmt.Fprintf(text, "  already exists: what is ignored is left as it is (%s), only the state changes\n", c.ignoredText())
		default:
			text.WriteString("  already as declared: only the state changes\n")
		}
	case Forget:
		if c.absent && resource.Purges(c.at.typeName, c.Recorded.Options) {
			text.WriteString("  no longer installed: nothing is purged, and its configuration files may still be there\n")
		}
		c.showLeftKey(text)
		c.showForgotten(text)
	}
	text.WriteString("\n")
}

// hidden tells that the content is, or was, sensitive. Even its digest would
// let anyone check a guess.
func (c *Change) hidden() bool {
	return !c.reveals && c.isSecret()
}

func (c *Change) isSecret() bool {
	return c.sensitive || c.Recorded != nil && c.Recorded.Sensitive
}

// showDrift shows what changed outside of tofa. The content is only
// compared when the change to apply does not show the same lines.
func (c *Change) showDrift(text *strings.Builder) {
	found := c.Actual
	if c.Action == Replace {
		found = c.Previous
	}
	at := ""
	if len(c.Recorded.Versions) > 0 {
		at = " applied at " + c.Recorded.Versions[0].AppliedAt.Format("2006-01-02 15:04:05 MST")
	}
	if found == nil {
		text.WriteString("  drift: deleted outside of tofa")
		if sum := digest(c.Recorded); sum != "" && !c.hidden() {
			fmt.Fprintf(text, " (sha256 %s%s)", short(sum), at)
		}
		text.WriteString("\n")
		return
	}
	text.WriteString("  drift: changed outside of tofa\n")
	for _, name := range slices.Sorted(maps.Keys(found.Attributes)) {
		if before, ok := c.Recorded.Attributes[name]; ok && !c.keptDrift.Attribute(name) && !c.matchedDrift.SameAttribute(name, before, found.Attributes[name]) {
			fmt.Fprintf(text, "    %s: %s -> %s\n", name, printable(before), printable(found.Attributes[name]))
		}
	}
	names := maps.Clone(c.Recorded.Brought)
	maps.Copy(names, found.Brought)
	for _, name := range slices.Sorted(maps.Keys(names)) {
		before, after := c.Recorded.Brought[name], found.Brought[name]
		if after == "" {
			after = "(none)"
		}
		if before != after && (!c.keptDrift.Versions() || before == "" || after == "(none)") {
			fmt.Fprintf(text, "    %s, that came with it: %s -> %s\n", printable(name), printable(before), printable(after))
		}
	}
	// Another version of a package has other files: that is one change.
	if c.keptDrift.Content() || digest(c.Recorded) == found.Digest() || !maps.Equal(c.Recorded.Brought, found.Brought) || c.sameContent || c.Recorded.Attributes["version"] != found.Attributes["version"] {
		return
	}
	if c.hidden() {
		text.WriteString("    the content changed: it is sensitive and is not shown\n")
		return
	}
	fmt.Fprintf(text, "    sha256: %s%s -> %s\n", short(digest(c.Recorded)), at, short(found.Digest()))
	shown := c.Action == Update && c.Desired != nil && c.Desired.Content != nil && c.Desired.Digest() == digest(c.Recorded)
	if !shown && c.Applied != nil {
		c.showContent(text, "applied", "found", c.Applied, found.Content)
	}
}

// showBrought tells what may be deleted with an object.
func showBrought(text *strings.Builder, object *resource.Object) {
	if len(object.Brought) > 0 {
		fmt.Fprintf(text, "  with what came with it, unless something else needs it: %s\n",
			printable(strings.Join(slices.Sorted(maps.Keys(object.Brought)), ", ")))
	}
}

// showNotPurged tells that a package is not purged, although its options ask for it.
func (c *Change) showNotPurged(text *strings.Builder) {
	if c.kind != nil && c.Recorded != nil && resource.Purges(c.before.typeName, c.Recorded.Options) && !resource.Purges(c.before.typeName, c.deletion()) {
		text.WriteString("  not purged, as another package replaces it: its configuration files may stay\n")
	}
}

// showPurge tells what a purge deletes for good.
func (c *Change) showPurge(text *strings.Builder) {
	if c.purges() {
		text.WriteString("  purge: the configuration files are deleted for good, and the data too if the package does so\n")
	}
}

// showDifference shows how to go from an object, nil when it is absent, to
// another one.
func (c *Change) showDifference(text *strings.Builder, from, to *resource.Object) {
	if to == nil {
		c.showDeferred(text)
		return
	}
	for _, name := range slices.Sorted(maps.Keys(to.Attributes)) {
		value := to.Attributes[name]
		switch {
		case from == nil:
			showValue(text, name, value)
		case from.Attributes[name] != value:
			fmt.Fprintf(text, "  %s: %s -> %s\n", name, printable(from.Attributes[name]), printable(value))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(to.Options)) {
		showValue(text, name, to.Options[name])
	}
	if to.Content == nil {
		return
	}
	var before []byte
	if from != nil {
		before = from.Content
	}
	c.showContent(text, "found", "declared", before, to.Content)
}

// showValue shows a value, as a block when it has several lines.
func showValue(text *strings.Builder, name, value string) {
	if !strings.Contains(value, "\n") {
		fmt.Fprintf(text, "  %s: %s\n", name, printable(value))
		return
	}
	fmt.Fprintf(text, "  %s:\n", name)
	for line := range strings.Lines(value) {
		fmt.Fprintf(text, "    %s\n", printable(strings.TrimSuffix(line, "\n")))
	}
}

// showOptions shows the options that are not those of the state.
func (c *Change) showOptions(text *strings.Builder) {
	names := maps.Clone(c.Recorded.Options)
	if names == nil {
		names = map[string]string{}
	}
	maps.Copy(names, c.Desired.Options)
	for _, name := range slices.Sorted(maps.Keys(names)) {
		before, after := c.Recorded.Options[name], c.Desired.Options[name]
		switch {
		case after == "":
			fmt.Fprintf(text, "  %s: no longer set\n", name)
		case before != after:
			showValue(text, name, after)
		}
	}
}

func (c *Change) showContent(text *strings.Builder, fromLabel, toLabel string, from, to []byte) {
	if string(from) == string(to) {
		return
	}
	if c.hidden() {
		text.WriteString("    the content changes: it is sensitive and is not shown\n")
		return
	}
	if len(from) > maxDiff || len(to) > maxDiff || !utf8.Valid(from) || !utf8.Valid(to) {
		fmt.Fprintf(text, "    the content changes: %d bytes -> %d bytes\n", len(from), len(to))
		return
	}
	for line := range strings.Lines(udiff.Unified(fromLabel, toLabel, string(from), string(to))) {
		fmt.Fprintf(text, "    %s\n", printable(strings.TrimSuffix(line, "\n")))
	}
}

// printable replaces the characters that could act on a terminal: the
// contents found on a machine are not trusted.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || unicode.IsPrint(r) {
			return r
		}
		return '\uFFFD'
	}, text)
}

func short(digest string) string {
	return digest[:min(len(digest), 12)]
}
