// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	validCronName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	validSchedule = regexp.MustCompile(`^(@(reboot|yearly|annually|monthly|weekly|daily|hourly)|[0-9A-Za-z*/,-]+( [0-9A-Za-z*/,-]+){4})$`)
)

// Cron is a command that cron runs at some times.
type Cron struct{}

// Key returns the attribute that identifies it.
func (Cron) Key() string { return "name" }

// Arguments returns its arguments.
func (Cron) Arguments() map[string]Argument {
	return map[string]Argument{
		"name": {Required: true, Check: func(value string) string {
			if !validCronName.MatchString(value) {
				return "The name has letters, digits, - and _: cron ignores the other ones."
			}
			return ""
		}},
		"schedule": {Required: true, Check: func(value string) string {
			if !validSchedule.MatchString(oneSpace(value)) {
				return `The schedule has five fields, as in "0 3 * * *", or is a word such as @daily.`
			}
			return ""
		}},
		"user":    {Check: checkName},
		"command": {Required: true, Text: true, Check: checkLine},
	}
}

// Object returns what the arguments describe.
func (Cron) Object(arguments map[string]string) *Object {
	object := &Object{Attributes: copySet(arguments, map[string]string{"user": "root"}, "name", "user")}
	object.Attributes["schedule"] = oneSpace(arguments["schedule"])
	object.Attributes["command"] = strings.TrimSpace(arguments["command"])
	return object
}

func cronPath(name string) string { return filepath.Join("/etc/cron.d", name) }

// Read returns what a file of cron runs, nil when there is none.
func (Cron) Read(root, name string) (*Object, error) {
	text, err := os.ReadFile(filepath.Join(root, cronPath(name)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var lines []string
	for line := range strings.Lines(string(text)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}
	words := 5
	if len(lines) == 1 && strings.HasPrefix(lines[0], "@") {
		words = 1
	}
	fields := []string{}
	if len(lines) == 1 {
		fields = strings.Fields(lines[0])
	}
	if len(fields) < words+2 {
		return nil, fmt.Errorf("%s does not hold one command", cronPath(name))
	}
	// The command keeps its own spaces.
	command := lines[0]
	for _, field := range fields[:words+1] {
		command = strings.TrimSpace(strings.TrimPrefix(command, field))
	}
	return &Object{Attributes: map[string]string{
		"name": name, "schedule": strings.Join(fields[:words], " "), "user": fields[words],
		"command": strings.ReplaceAll(command, `\%`, "%"),
	}}, nil
}

// Write replaces the file of cron. For cron, % is the end of a line.
func (Cron) Write(root string, object *Object) error {
	if _, err := os.Stat(filepath.Join(root, "etc", "cron.d")); err != nil {
		return errors.New("this machine has no /etc/cron.d: install cron first")
	}
	a := object.Attributes
	return writeSystemFile(root, cronPath(a["name"]), "# Managed by tofa.\n"+
		a["schedule"]+" "+a["user"]+" "+strings.ReplaceAll(a["command"], "%", `\%`)+"\n")
}

// Removable is always true, as for a file.
func (Cron) Removable(bool) bool { return true }

// Delete removes the file of cron.
func (Cron) Delete(root, name string) error { return File{}.Delete(root, cronPath(name)) }
