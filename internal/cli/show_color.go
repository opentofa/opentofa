// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/opentofa/opentofa/internal/plan"
)

// actionStyle returns the style of what a change does.
func actionStyle(action plan.Action) string {
	switch action {
	case plan.Create:
		return green
	case plan.Replace, plan.Delete:
		return red
	case plan.Run:
		return magenta
	case plan.Adopt, plan.Forget, plan.Refresh, plan.Rename:
		// Only the state changes.
		return cyan
	}
	return yellow
}

var (
	// changeLine is the first line of a change, countPart what the summary tells
	// of an action, and hunkLine what starts a part of a diff.
	changeLine = regexp.MustCompile(`^(\S.*: )(create|update|replace|delete|refresh|adopt|run|rename|forget|to check)$`)
	countPart  = regexp.MustCompile(`\d+ to ([a-z]+)`)
	hunkLine   = regexp.MustCompile(`^    @@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@$`)
)

// paintPlan gives its colors to the text of a plan, only for an output that
// shows them. It works on the text because a saved plan only has this: what a
// change shows is always indented, which tells it from the rest.
func paintPlan(w io.Writer, text string) string {
	if !colored(w) {
		return text
	}
	var painted strings.Builder
	outputs := false
	// The lines of the diff that are left to read, before and after.
	before, after := 0, 0
	for line := range strings.Lines(text) {
		body := strings.TrimSuffix(line, "\n")
		content, inDiff := strings.CutPrefix(body, "    ")
		style := ""
		switch {
		case inDiff && before+after > 0:
			switch {
			case strings.HasPrefix(content, "-"):
				before, style = before-1, red
			case strings.HasPrefix(content, "+"):
				after, style = after-1, green
			case strings.HasPrefix(content, " "):
				before, after = before-1, after-1
			}
			line = "    " + paint(w, style, line[4:])
		case strings.HasPrefix(body, "Plan: "):
			line = paint(w, bold, "Plan:") + countPart.ReplaceAllStringFunc(strings.TrimPrefix(line, "Plan:"), func(part string) string {
				return paint(w, actionStyle(plan.Action(countPart.FindStringSubmatch(part)[1])), part)
			})
		case strings.HasPrefix(body, "No changes: "):
			line = paint(w, green, line)
		case strings.HasPrefix(body, "Not planned: "):
			line = paint(w, yellow, "Not planned:") + strings.TrimPrefix(line, "Not planned:")
		case strings.HasPrefix(body, "Not complete: "), !strings.HasPrefix(body, " ") && strings.HasSuffix(body, ": unreachable"):
			line = paint(w, yellow, line)
		case strings.HasPrefix(body, "The state is "):
			line = paint(w, yellow, line)
		case body == "Outputs:":
			outputs = true
			line = paint(w, bold, line)
		case outputs:
			// The values are left as they are.
		case strings.HasPrefix(body, "  drift: "),
			body == "  already exists: it will be overwritten",
			body == "  the new one already exists: it will be overwritten":
			line = paint(w, yellow, line)
		default:
			if found := changeLine.FindStringSubmatch(body); found != nil {
				line = paint(w, bold, found[1]) + paint(w, actionStyle(plan.Action(found[2])), line[len(found[1]):])
			} else if found := hunkLine.FindStringSubmatch(body); found != nil {
				before, after = lines(found[1]), lines(found[2])
				line = "    " + paint(w, cyan, line[4:])
			}
		}
		painted.WriteString(line)
	}
	return painted.String()
}

// lines returns how many lines a part of a diff has, one when it does not tell.
func lines(count string) int {
	if number, err := strconv.Atoi(count); err == nil {
		return number
	}
	return 1
}
