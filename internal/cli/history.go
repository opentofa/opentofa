// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/version"
)

const (
	// actorVariable gives a name to whoever runs the command.
	actorVariable = "TOFA_ACTOR"
	longestActor  = 200
	// usualEntries is the number of entries that history shows.
	usualEntries = 20
)

// entry returns what the history tells of a command, without its changes.
func (s source) entry(command string) (state.Entry, error) {
	entry := state.Entry{Command: command, Version: version.Version, Account: state.Account(), Actor: os.Getenv(actorVariable), Commit: s.commit(), Replace: s.options.Replace, Targets: s.targets(), Excludes: s.excludes()}
	if utf8.RuneCountInString(entry.Actor) > longestActor || strings.ContainsFunc(entry.Actor, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return entry, fmt.Errorf("%s names who runs the command in the history: it is one line of at most %d characters. Nothing was changed", actorVariable, longestActor)
	}
	if s.saved != nil {
		entry.PlannedAt = s.saved.MadeAt
	}
	return entry, nil
}

// commit returns the commit of git that the configuration is at, or was at when its plan
// was saved. It is empty when it is not known.
func (s source) commit() string {
	switch {
	case s.saved != nil:
		return s.saved.Commit
	case s.stack != nil:
		// Its files choose the units and give their values.
		return commitOf(stackOfHome(s.home))
	}
	return commitOf(s.dir)
}

func resultOf(err error) state.Result {
	if err != nil {
		return state.Failed
	}
	return state.Done
}

// showHistory shows what the last commands did to the state.
func showHistory(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("history")
	asJSON := flags.Bool("json", false)
	last := flags.Int("last", usualEntries)
	from, code, ok := parseSource(flags, args, stderr)
	switch {
	case !ok:
		return code
	case *last < 1:
		return usageError(stderr, "-last is the number of commands to show, 1 or more")
	}
	saved, err := storeOf(from)
	if err != nil {
		return failure(stderr, err)
	}
	entries, unread, err := saved.History(*last)
	if err != nil {
		return failure(stderr, err)
	}
	if *asJSON {
		if entries == nil {
			entries = []*state.Entry{}
		}
		code = printJSON(stdout, stderr, struct {
			jsonHeader
			Entries []*state.Entry `json:"entries"`
		}{newJSONHeader(), entries})
	} else {
		code = printTo(stdout, historyText(stdout, entries, len(unread) == 0))
	}
	if len(unread) > 0 {
		return failure(stderr, errors.Join(unread...))
	}
	return code
}

// historyText returns the entries for a person, the last one first. They are complete when
// none is missing between two of them.
func historyText(stdout io.Writer, entries []*state.Entry, complete bool) string {
	if len(entries) == 0 && complete {
		return "The history is empty: no command has changed the state since it is kept.\n"
	}
	var text strings.Builder
	for i, one := range entries {
		if i > 0 {
			text.WriteString("\n")
			if next := entries[i-1]; complete && one.Result != "" && one.Serial != next.SerialBefore {
				fmt.Fprintf(&text, "%s the state went from %d to %d without the history: an older tofa changed it, or entries are missing.\n\n",
					paint(stdout, yellow, "Note:"), one.Serial, next.SerialBefore)
			}
		}
		how := harmless(string(one.Result))
		if how == "" {
			how = "stopped before its end"
			if i == 0 {
				how = "not ended: it still runs, or was stopped"
			}
		}
		text.WriteString(paint(stdout, bold, fmt.Sprintf("%d  %s  %s: %s", one.Number, localTime(one.StartedAt), harmless(one.Command), how)) + "\n")
		who := one.Account
		if one.Actor != "" {
			who = one.Actor + " (" + one.Account + ")"
		}
		text.WriteString("  by " + harmless(who) + "\n")
		if one.Commit != "" {
			text.WriteString("  commit " + harmless(one.Commit) + "\n")
		}
		if !one.PlannedAt.IsZero() {
			text.WriteString("  plan saved on " + localTime(one.PlannedAt) + "\n")
		}
		if len(one.Targets) > 0 {
			text.WriteString("  only for " + harmless(strings.Join(one.Targets, ", ")) + "\n")
		}
		if len(one.Excludes) > 0 {
			text.WriteString("  without " + harmless(strings.Join(one.Excludes, ", ")) + "\n")
		}
		if len(one.Replace) > 0 {
			text.WriteString("  asked to replace " + harmless(strings.Join(one.Replace, ", ")) + "\n")
		}
		fmt.Fprintf(&text, "  state %d to %d\n", one.SerialBefore, one.Serial)
		for _, change := range one.Changes {
			text.WriteString("  " + changeText(change) + "\n")
		}
	}
	return text.String()
}

func localTime(at time.Time) string { return at.Local().Format("2006-01-02 15:04:05 -0700") }

func changeText(change state.EntryChange) string {
	text := harmless(change.Address)
	if change.Host != "" {
		text += " on " + harmless(change.Host)
	}
	if text += ": " + harmless(change.Action); change.Former != "" {
		text += " from " + harmless(change.Former)
	}
	for _, one := range []struct {
		told bool
		text string
	}{{change.Erases, "erases a disk"}, {change.Purged, "deletes the configuration files too"}, {change.Restarts, "restarts the machine"}} {
		if one.told {
			text += ", " + one.text
		}
	}
	if change.Result == "" {
		return text + ", not known whether it is done"
	}
	return text + ", " + harmless(string(change.Result))
}
