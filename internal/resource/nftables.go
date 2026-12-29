// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const nftablesUnit = "tofa-nftables.service"

// Where the tables are. The tests use other directories.
var (
	// nftablesRules holds the tables to load when the machine starts.
	nftablesRules = "/etc/tofa/nftables"
	// nftablesLoaded holds the tables as nft shows them once loaded.
	nftablesLoaded = "/var/lib/tofa/nftables"
	systemdUnits   = "/etc/systemd/system"
)

// nftablesService loads the tables. The service of the distribution can empty
// everything: it goes first.
const nftablesService = `[Unit]
Description=Tables of nftables managed by tofa
Wants=network-pre.target
Before=network-pre.target shutdown.target
After=nftables.service
Conflicts=shutdown.target
DefaultDependencies=no
RequiresMountsFor=/etc/tofa/nftables

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/sh -c 'for table in /etc/tofa/nftables/*.nft; do nft -f "$table" || failed=1; done; exit $${failed:-0}'

[Install]
WantedBy=sysinit.target
`

var validTable = regexp.MustCompile(`^(ip|ip6|inet|arp|bridge|netdev) [A-Za-z_][A-Za-z0-9_]*$`)

// Nftables is a table of nftables. The other tables are left as they are.
type Nftables struct{}

// Key returns the attribute that identifies a table.
func (Nftables) Key() string { return "table" }

// Arguments returns the arguments of a table.
func (Nftables) Arguments() map[string]Argument {
	return map[string]Argument{
		"table": {Required: true, Check: func(value string) string {
			if !validTable.MatchString(value) {
				return `A table is written as its family and its name, such as "inet filter".`
			}
			return ""
		}},
		"rules": {Required: true, Secret: true, Content: true, Text: true},
	}
}

// Object returns the table that the arguments describe.
func (Nftables) Object(arguments map[string]string) *Object {
	return &Object{Attributes: map[string]string{"table": arguments["table"]}, Content: []byte(arguments["rules"])}
}

// tableScript replaces a table at once.
func tableScript(table, rules string) string {
	return tableStart(table) + rules + tableEnd
}

func tableStart(table string) string {
	return "table " + table + "\ndelete table " + table + "\ntable " + table + " {\n"
}

const tableEnd = "\n}\n"

func tablePaths(table string) (rules, loaded string) {
	name := strings.ReplaceAll(table, " ", "-")
	return filepath.Join(nftablesRules, name+".nft"), filepath.Join(nftablesLoaded, name+".nft")
}

// Read returns the table, nil when there is none. nft does not show the rules
// as they were written: when they are still those that were loaded, what was
// written is returned.
func (n Nftables) Read(root, table string) (*Object, error) {
	return n.ReadErasing(root, table, func(text string) string { return text })
}

// ReadErasing does the same, when what differs from what was loaded is erased.
func (Nftables) ReadErasing(root, table string, erase func(string) string) (*Object, error) {
	if err := running(root); err != nil {
		return nil, err
	}
	live, err := listTable(root, table)
	if errors.Is(err, exec.ErrNotFound) || err == nil && live == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	body := strings.TrimSuffix(strings.TrimPrefix(live, "table "+table+" {\n"), "}\n")
	object := &Object{Attributes: map[string]string{"table": table}, Content: []byte(body)}
	rules, loaded := tablePaths(table)
	before, err := os.ReadFile(loaded)
	if err != nil || erase(string(before)) != erase(live) {
		return object, ignoreMissing(err)
	}
	written, err := os.ReadFile(rules)
	if err != nil {
		return object, ignoreMissing(err)
	}
	if text, ok := strings.CutPrefix(string(written), tableStart(table)); ok {
		object.Content = []byte(strings.TrimSuffix(text, tableEnd))
	}
	return object, nil
}

func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// dynamicSet finds a set that the rules fill themselves.
var dynamicSet = regexp.MustCompile(`(?m)^\s*flags .*\bdynamic\b`)

// listTable returns a table without its counters, or nothing when there is no
// such table. The elements of the sets are left out when rules add some.
func listTable(root, table string) (string, error) {
	list := append([]string{"list", "table"}, strings.Fields(table)...)
	text, err := output(root, "nft", append([]string{"--stateless"}, list...)...)
	if err == nil && dynamicSet.MatchString(text) {
		text, err = output(root, "nft", append([]string{"--stateless", "--terse"}, list...)...)
	}
	if err != nil && strings.Contains(err.Error(), "No such file or directory") {
		return "", nil
	}
	return text, err
}

// Write loads the table, now and when the machine starts.
func (Nftables) Write(root string, object *Object) error {
	if err := running(root); err != nil {
		return err
	}
	table := object.Attributes["table"]
	rules, loaded := tablePaths(table)
	for _, directory := range []string{nftablesRules, nftablesLoaded} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return err
		}
	}
	file := File{}.Object(map[string]string{
		"path": rules, "mode": "0600", "content": tableScript(table, string(object.Content)), "validate": "nft --check --file %s",
	})
	if err := (File{}).Write(root, file); err != nil {
		return err
	}
	if _, err := output(root, "nft", "--file", rules); err != nil {
		return err
	}
	live, err := listTable(root, table)
	if err != nil {
		return err
	}
	if err := (File{}).Write(root, File{}.Object(map[string]string{"path": loaded, "mode": "0600", "content": live})); err != nil {
		return err
	}
	if err := writeSystemFile(root, filepath.Join(systemdUnits, nftablesUnit), nftablesService); err != nil {
		return err
	}
	if _, err := output(root, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	_, err = output(root, "systemctl", "enable", nftablesUnit)
	return err
}

// Removable tells that a table that was already there is kept.
func (Nftables) Removable(adopted bool) bool { return !adopted }

// Delete removes the table, and what loads it.
func (Nftables) Delete(root, table string) error {
	live, err := listTable(root, table)
	if err != nil {
		return err
	}
	if live != "" {
		if _, err := output(root, "nft", append([]string{"delete", "table"}, strings.Fields(table)...)...); err != nil {
			return err
		}
	}
	rules, loaded := tablePaths(table)
	if err := errors.Join(File{}.Delete(root, rules), File{}.Delete(root, loaded)); err != nil {
		return err
	}
	if left, err := filepath.Glob(filepath.Join(nftablesRules, "*.nft")); err != nil || len(left) > 0 {
		return err
	}
	unit := filepath.Join(systemdUnits, nftablesUnit)
	if _, err := os.Stat(unit); err != nil {
		return ignoreMissing(err)
	}
	if _, err := output(root, "systemctl", "disable", nftablesUnit); err != nil {
		return err
	}
	return File{}.Delete(root, unit)
}
