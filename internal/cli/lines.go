// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/version"
)

// linesFormat is the version of what the lines of JSON have. It only grows when what other
// programs read has another meaning or is gone, not when there is more of it.
const linesFormat = "1.0"

// The types of the lines that are more than a message. The names are those of tofu.
const (
	lineVersion    = "version"
	linePlanned    = "planned_change"
	lineSummary    = "change_summary"
	lineApplied    = "apply_complete"
	lineOutputs    = "outputs"
	lineDiagnostic = "diagnostic"
	lineAddress    = "resource_address"
	lineWorkspaces = "workspace_list"
)

// events writes what a command tells as JSON, one object on each line.
type events struct {
	mutex  sync.Mutex
	w      io.Writer
	failed error
}

// tell writes a line. The kind is empty for a message, and more is what the kind has.
func (e *events) tell(level, unit, message, kind string, more map[string]any) {
	line := map[string]any{"@level": level, "@message": message, "@module": "tofa.ui", "@timestamp": time.Now().Format("2006-01-02T15:04:05.000000Z07:00")}
	for name, value := range more {
		line[name] = value
	}
	if kind != "" {
		line["type"] = kind
	}
	if unit != "" {
		line["unit"] = unit
	}
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(line)
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if err == nil && e.failed == nil {
		_, err = e.w.Write(text.Bytes())
	}
	if e.failed == nil {
		e.failed = err
	}
}

// begin tells the version, which comes first.
func (e *events) begin() {
	e.tell("info", "", "tofa "+version.Version, lineVersion, map[string]any{"tofa": version.Version, "ui": linesFormat})
}

// painted finds the styles, which are only for a terminal.
var painted = regexp.MustCompile("\x1b\\[[0-9]*m")

// messages gives the lines of a text to the events.
type messages struct {
	mutex sync.Mutex
	rest  string
}

func (m *messages) add(text string, tell func(line string)) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	lines := strings.Split(m.rest+text, "\n")
	m.rest = lines[len(lines)-1]
	for _, line := range lines[:len(lines)-1] {
		if line = strings.TrimSpace(painted.ReplaceAllString(line, "")); line != "" {
			tell(line)
		}
	}
}

// Write writes a text, as lines of JSON too or instead when the options ask for them.
func (s screen) Write(text []byte) (int, error) {
	if s.view != nil && s.view.events != nil && !s.quiet {
		level := "info"
		if s.isError {
			level = "warn"
		}
		s.said.add(string(text), func(line string) { s.view.events.tell(level, s.unit, line, "", nil) })
		if s.view.onlyEvents {
			return len(text), s.view.events.failed
		}
	}
	return s.Writer.Write(text)
}

// quiet returns an output for a person only: what is written there has its own events.
func quiet(w io.Writer) io.Writer {
	shown, ok := w.(screen)
	if !ok || shown.view == nil || shown.view.events == nil {
		return w
	}
	if shown.view.onlyEvents {
		return io.Discard
	}
	shown.quiet = true
	return shown
}

// ofUnit returns an output whose events tell the unit that they are about.
func ofUnit(w io.Writer, name string) io.Writer {
	if shown, ok := w.(screen); ok {
		shown.unit, shown.said = name, &messages{}
		return shown
	}
	return w
}

// tell writes an event, if the options ask for them.
func tell(w io.Writer, level, message, kind string, more map[string]any) {
	if shown, ok := w.(screen); ok && shown.view != nil && shown.view.events != nil {
		shown.view.events.tell(level, shown.unit, painted.ReplaceAllString(message, ""), kind, more)
	}
}

// openEvents has a command write its events: on its output instead of the texts, or in a file
// beside them.
func (v *view) openEvents() error {
	if !v.eventsOut && v.eventsFile == "" {
		return nil
	}
	to := v.stdout
	if v.eventsFile != "" {
		file, err := os.OpenFile(v.eventsFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		v.closeEvents = file.Close
		if to = file; v.eventsOut {
			to = io.MultiWriter(v.stdout, file)
		}
	}
	v.events, v.onlyEvents = &events{w: to}, v.eventsOut
	v.events.begin()
	return nil
}

// end closes the file of the events. An event that could not be written is an error.
func (v *view) end() error {
	if v.events == nil {
		return nil
	}
	err := v.events.failed
	if v.closeEvents != nil {
		if closing := v.closeEvents(); err == nil {
			err = closing
		}
	}
	return err
}

// tellDiagnostics writes the errors and the warnings of a configuration.
func tellDiagnostics(w io.Writer, diags hcl.Diagnostics) {
	for _, one := range diags {
		shown, level, title := diagnosticOf(one), "error", "Error: "
		if one.Severity == hcl.DiagWarning {
			level, title = "warn", "Warning: "
		}
		tell(w, level, title+one.Summary, lineDiagnostic, map[string]any{"diagnostic": shown})
	}
}

// tellChange writes a change that is planned, or done.
func tellChange(w io.Writer, kind string, change state.EntryChange) {
	resource := map[string]any{"addr": change.Address}
	if change.Host != "" {
		resource["host"] = change.Host
	}
	what, message := "change", change.Address+": plan to "+change.Action
	if kind == lineApplied {
		what, message = "hook", change.Address+": "+change.Action+" done"
	}
	tell(w, "info", message, kind, map[string]any{what: map[string]any{"resource": resource, "action": change.Action}})
}

// tellSummary writes how many changes of each kind there are. Those of tofu are counted as it
// does, and actions has all of them.
func tellSummary(w io.Writer, operation, message string, list []state.EntryChange) {
	actions, counts := map[string]int{}, map[string]any{}
	for _, one := range list {
		if !strings.HasPrefix(one.Address, "output.") {
			actions[one.Action]++
		}
	}
	counts["add"] = actions[string(plan.Create)] + actions[string(plan.Replace)]
	counts["change"] = actions[string(plan.Update)]
	counts["remove"] = actions[string(plan.Delete)] + actions[string(plan.Replace)]
	counts["import"] = actions[string(plan.Adopt)]
	counts["forget"] = actions[string(plan.Forget)]
	counts["operation"], counts["actions"] = operation, actions
	tell(w, "info", message, lineSummary, map[string]any{"changes": counts})
}

// tellOutputs writes the values of the outputs, except the sensitive ones.
func tellOutputs(w io.Writer, outputs map[string]*state.Output) {
	list := map[string]any{}
	for name, one := range outputs {
		if one.Sensitive && !viewOf(w).sensitive {
			list[name] = map[string]any{"sensitive": true}
			continue
		}
		list[name] = map[string]any{"sensitive": one.Sensitive, "type": one.Type, "value": one.Value}
	}
	tell(w, "info", "Outputs", lineOutputs, map[string]any{"outputs": list})
}
