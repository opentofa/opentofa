// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Service is a unit of systemd: whether it runs, and whether it starts with
// the machine.
type Service struct{}

var validUnit = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:@\\-]*$`)

func checkBoolean(value string) string {
	if value != "true" && value != "false" {
		return "The value is true or false."
	}
	return ""
}

// stopOnDelete is the option of a service to stop once it is not declared.
const stopOnDelete = "stop_on_delete"

// Key returns the attribute that identifies a service.
func (Service) Key() string { return "name" }

// Arguments returns the arguments of a service.
func (Service) Arguments() map[string]Argument {
	return map[string]Argument{
		"name": {Required: true, Check: func(value string) string {
			if !validUnit.MatchString(value) {
				return "This is not the name of a service."
			}
			return ""
		}},
		"running":    {Check: checkBoolean},
		"enabled":    {Check: checkBoolean},
		stopOnDelete: {Option: true, Check: checkBoolean},
	}
}

// Object returns the service that the arguments describe. What is not
// declared is left as it is.
func (Service) Object(arguments map[string]string) *Object {
	object := declared(arguments)
	delete(object.Attributes, stopOnDelete)
	if arguments[stopOnDelete] == "true" {
		object.Options = map[string]string{stopOnDelete: "true"}
	}
	return object
}

// Read returns the service with a name, nil when systemd does not know it.
func (Service) Read(root, name string) (*Object, error) {
	if err := running(root); err != nil {
		return nil, err
	}
	text, err := output(root, "systemctl", "show", "--property=LoadState,ActiveState,UnitFileState", "--", name)
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("this machine has no systemctl: only the services of systemd are managed")
	}
	if err != nil {
		return nil, err
	}
	properties := map[string]string{}
	for line := range strings.Lines(text) {
		property, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		properties[property] = value
	}
	if properties["LoadState"] == "not-found" {
		return nil, nil
	}
	active, enabled := properties["ActiveState"], properties["UnitFileState"]
	return &Object{Attributes: map[string]string{
		"name":    name,
		"running": strconv.FormatBool(active == "active" || active == "reloading"),
		"enabled": strconv.FormatBool(enabled == "enabled" || enabled == "enabled-runtime"),
	}}, nil
}

// Write starts or stops the service, and enables or disables it.
func (Service) Write(root string, object *Object) error {
	if err := running(root); err != nil {
		return err
	}
	// The file of the unit may have just changed.
	if _, err := output(root, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	for _, step := range []struct{ attribute, yes, no string }{
		{"enabled", "enable", "disable"},
		{"running", "start", "stop"},
	} {
		verb := ""
		switch object.Attributes[step.attribute] {
		case "true":
			verb = step.yes
		case "false":
			verb = step.no
		default:
			continue
		}
		if _, err := output(root, "systemctl", verb, "--", object.Attributes["name"]); err != nil {
			return err
		}
	}
	return nil
}

// Removable leaves the choice to the options.
func (Service) Removable(bool) bool { return true }

// CanDelete tells whether the service is stopped once it is no longer
// declared. Otherwise it is left as it is: it belongs to its package.
func (Service) CanDelete(options map[string]string) bool { return options[stopOnDelete] == "true" }

// DeleteWith stops and disables the service.
func (s Service) DeleteWith(root, name string, options map[string]string) error {
	if !s.CanDelete(options) {
		return s.Delete(root, name)
	}
	if err := running(root); err != nil {
		return err
	}
	_, err := output(root, "systemctl", "disable", "--now", "--", name)
	return err
}

// Delete is not possible without its options.
func (Service) Delete(string, string) error { return errors.New("a service cannot be deleted") }

// running checks that the root is the one of the running system.
func running(root string) error {
	if root != "/" {
		return errors.New("a service is only managed on a running system")
	}
	return nil
}
