// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The history tells what the commands did to the state. Each command has a file of its
// own, that no other one writes: it is there before the first change, and completed at
// the end. The state does not name them, so that a version that does not know them
// still reads it.
const (
	historyName   = "history"
	historyFormat = 1
	// MaxEntries is the number of commands that the history keeps.
	MaxEntries = 500
)

// progressEvery is the time between two writes of what is done so far: without the end
// of its command, the entry is no older than that.
var progressEvery = 10 * time.Second

// Entry tells what a command did to a state. It has names, and no value: neither an
// error, which may show one, nor the options of the command but those that are addresses.
type Entry struct {
	// Number grows with each entry of a state.
	Number int `json:"number"`
	// Command is the name of the command, without its options.
	Command string `json:"command"`
	// Version is the one of tofa.
	Version   string    `json:"tofa_version"`
	StartedAt time.Time `json:"started_at"`
	// EndedAt and Result are empty as long as the command runs, and stay so when it is
	// killed.
	EndedAt time.Time `json:"ended_at,omitzero"`
	Result  Result    `json:"result,omitempty"`
	// Account is the user and the computer that ran the command, as the computer names
	// them, and Actor a name that was given. Nothing proves them.
	Account string `json:"account"`
	Actor   string `json:"actor,omitempty"`
	// Replace holds the addresses that the command was asked to replace.
	Replace []string `json:"replace,omitempty"`
	// Targets holds the addresses that it was asked to choose, without any for all of them.
	Targets []string `json:"targets,omitempty"`
	// Excludes holds those that it was asked to leave out.
	Excludes []string `json:"excludes,omitempty"`
	// Commit is the commit of git that the configuration was at, and PlannedAt when the
	// saved plan was made, if there was one.
	Commit    string    `json:"commit,omitempty"`
	PlannedAt time.Time `json:"planned_at,omitzero"`
	// SerialBefore and Serial are the numbers of the state before the command and after
	// what it did so far.
	SerialBefore int `json:"serial_before"`
	Serial       int `json:"serial"`
	// Changes are those that the command makes.
	Changes []EntryChange `json:"changes"`
}

// EntryChange is what a command does to an address.
type EntryChange struct {
	Address string `json:"address"`
	// Former is the address that it had before, if it was renamed.
	Former string `json:"former,omitempty"`
	Host   string `json:"host,omitempty"`
	Action string `json:"action"`
	// Erases tells that a disk that was not empty is erased, Purged that a package is deleted
	// with its configuration files, and Restarts that the machine restarts on the system that
	// was installed.
	Erases   bool `json:"erases,omitempty"`
	Purged   bool `json:"purged,omitempty"`
	Restarts bool `json:"restarts,omitempty"`
	// Result is empty when it is not known: the command did not end.
	Result Result `json:"result,omitempty"`
}

// Result is how a command, or one of its changes, ended.
type Result string

// The results.
const (
	Done Result = "done"
	// Failed is also the result of what was done in part.
	Failed Result = "failed"
	// NotMade is a change that was not started.
	NotMade Result = "not made"
)

// history is the entry of the command that uses a store.
type history struct {
	mutex sync.Mutex
	entry Entry
	// name is the one of its file, empty before the first write.
	name string
	// savedAt is when it was last written.
	savedAt time.Time
}

// savedEntry is the content of the file of an entry.
type savedEntry struct {
	Format int `json:"format"`
	Entry
}

// Describe has the history tell what this command does to the state. The entry is
// written before the state is, or by Begin. One without a command is none.
func (s *Store) Describe(entry Entry) {
	if entry.Command == "" {
		return
	}
	entry.Changes = slices.Clone(entry.Changes)
	s.history = &history{entry: entry}
}

// Begin writes the entry of this command, before it changes anything: what nobody could
// find later is not done. The store must be locked.
func (s *Store) Begin() error {
	h := s.history
	if h == nil {
		return nil
	}
	h.mutex.Lock()
	defer h.mutex.Unlock()
	if h.name != "" {
		return nil
	}
	names, err := s.files.list(historyName)
	if err != nil {
		return fmt.Errorf("the history of the state cannot be read, and nothing was changed: %w", err)
	}
	entries := entriesOf(names, s.inClear)
	h.entry.Number = 1
	if len(entries) > 0 {
		h.entry.Number = entries[0].number + 1
	}
	for _, old := range entries[min(len(entries), MaxEntries-1):] {
		for _, name := range old.names {
			if err := s.files.remove(name); err != nil {
				return fmt.Errorf("the history of the state cannot forget its first entries, and nothing was changed: %w", err)
			}
		}
	}
	h.entry.StartedAt = time.Now().UTC().Truncate(time.Second)
	h.entry.SerialBefore, h.entry.Serial = s.serial, s.serial
	name := fmt.Sprintf("%s/%08d-%s.%s", historyName, h.entry.Number, rand.Text()[:8], extension(s.inClear))
	if err := s.writeEntry(name, &h.entry); err != nil {
		return fmt.Errorf("the history of the state cannot be written, and nothing was changed: %w", err)
	}
	h.name, h.savedAt = name, time.Now()
	return nil
}

// Tell adds a change to the entry of this command, or completes the one that has its
// address.
func (s *Store) Tell(change EntryChange) {
	if h := s.history; h != nil {
		h.mutex.Lock()
		defer h.mutex.Unlock()
		h.tell(change)
	}
}

func (h *history) tell(change EntryChange) {
	i := slices.IndexFunc(h.entry.Changes, func(one EntryChange) bool { return one.Address == change.Address })
	if i < 0 {
		h.entry.Changes = append(h.entry.Changes, change)
	} else {
		h.entry.Changes[i] = change
	}
}

// End completes the entry of this command, if it was written, with the changes that it
// ended with. The store must be locked.
func (s *Store) End(result Result, changes []EntryChange) error {
	h := s.history
	if h == nil {
		return nil
	}
	h.mutex.Lock()
	defer h.mutex.Unlock()
	s.history = nil
	if h.name == "" {
		return nil
	}
	h.entry.Changes = slices.Clone(changes)
	h.entry.Result, h.entry.EndedAt = result, time.Now().UTC().Truncate(time.Second)
	if err := s.writeEntry(h.name, &h.entry); err != nil {
		return fmt.Errorf("the history of the state does not tell how this command ended: %w", err)
	}
	return nil
}

// follow keeps in the entry of this command that the state was written, and saves it from
// time to time. A failure is left to the end.
func (s *Store) follow(serial int) {
	h := s.history
	if h == nil {
		return
	}
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.entry.Serial = serial
	if h.name != "" && time.Since(h.savedAt) >= progressEvery {
		h.savedAt = time.Now()
		_ = s.writeEntry(h.name, &h.entry)
	}
}

func (s *Store) writeEntry(name string, entry *Entry) error {
	saved := savedEntry{Format: historyFormat, Entry: *entry}
	if saved.Changes == nil {
		saved.Changes = []EntryChange{}
	}
	text, err := Readable(&saved)
	if err == nil && !s.inClear {
		if text, err = compressed(text); err == nil {
			text, err = s.encrypt(text)
		}
	}
	if err != nil {
		return err
	}
	return s.files.add(name, text)
}

func compressed(text []byte) ([]byte, error) {
	var short bytes.Buffer
	writer := gzip.NewWriter(&short)
	_, err := writer.Write(text)
	// The end is only written now.
	err = errors.Join(err, writer.Close())
	return short.Bytes(), err
}

// entryPattern is the name of the file of an entry. Its text keeps two commands from
// having the same one, if one of them lost its lock.
var entryPattern = regexp.MustCompile(`^` + historyName + `/([0-9]{8,12})-[A-Z2-7]{8}\.(age|json)$`)

func extension(inClear bool) string {
	if inClear {
		return "json"
	}
	return "age"
}

// entryFile is where an entry is: in both forms after an interrupted conversion, first the
// one that the store writes.
type entryFile struct {
	number int
	names  []string
}

// entriesOf returns the entries that some files have, the last one first.
func entriesOf(names []string, inClear bool) []entryFile {
	names = slices.Sorted(slices.Values(names))
	var entries []entryFile
	for _, name := range slices.Backward(names) {
		parts := entryPattern.FindStringSubmatch(name)
		if parts == nil {
			continue
		}
		number, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		if last := len(entries) - 1; last >= 0 && withoutExtension(entries[last].names[0]) == withoutExtension(name) {
			entries[last].names = append(entries[last].names, name)
			if parts[2] == extension(inClear) {
				slices.Reverse(entries[last].names)
			}
			continue
		}
		entries = append(entries, entryFile{number: number, names: []string{name}})
	}
	slices.SortStableFunc(entries, func(a, b entryFile) int { return b.number - a.number })
	return entries
}

func withoutExtension(name string) string { return strings.TrimSuffix(name, path.Ext(name)) }

// History returns the last entries, the last one first. It takes no lock, and changes
// nothing. An entry that cannot be read does not hide the others: its error is in the
// second list.
func (s *Store) History(last int) (entries []*Entry, unread []error, err error) {
	names, err := s.files.names(historyName)
	if err != nil {
		return nil, nil, err
	}
	files := entriesOf(names, s.inClear)
	if len(files) == 0 {
		return nil, nil, s.files.gone()
	}
	for _, file := range files[:min(last, len(files))] {
		entry, err := s.readEntry(file)
		if errors.Is(err, fs.ErrNotExist) {
			// A command that runs now has just forgotten the oldest ones.
			continue
		}
		if err != nil {
			unread = append(unread, err)
			continue
		}
		entries = append(entries, entry)
	}
	return entries, unread, nil
}

func (s *Store) readEntry(file entryFile) (*Entry, error) {
	name := file.names[0]
	text, err := s.files.read(name)
	if err != nil {
		return nil, err
	}
	if !isSealed(text) {
		if !s.inClear && !s.trusted {
			return nil, fmt.Errorf("%s: this entry of the history is not encrypted, and the state is: whoever writes in the bucket may have put it there", s.files.path(name))
		}
	} else if text, err = s.open(name, text); err != nil {
		return nil, err
	} else if text, err = expanded(text); err != nil {
		return nil, fmt.Errorf("%s: %w", s.files.path(name), errDamaged)
	}
	var saved savedEntry
	if err := json.Unmarshal(text, &saved); err != nil {
		return nil, fmt.Errorf("%s: %w", s.files.path(name), errDamaged)
	}
	if saved.Format != historyFormat {
		return nil, fmt.Errorf("%s has the format %d and this version reads the format %d", s.files.path(name), saved.Format, historyFormat)
	}
	if saved.Number != file.number {
		// Whoever writes in the bucket cannot make an encrypted entry, but can move one.
		return nil, fmt.Errorf("%s: this is the entry %d of the history, under the name of another one", s.files.path(name), saved.Number)
	}
	return &saved.Entry, nil
}

func expanded(text []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(text))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(reader)
}

// copyHistory writes the entries of a store in another one, in its form.
func copyHistory(from, to *Store) error {
	names, err := from.files.list(historyName)
	if err != nil {
		return err
	}
	for _, file := range entriesOf(names, from.inClear) {
		entry, err := from.readEntry(file)
		if err != nil {
			return err
		}
		name := withoutExtension(file.names[0]) + "." + extension(to.inClear)
		if err := to.writeEntry(name, entry); err != nil {
			return err
		}
		if _, err := to.readEntry(entryFile{file.number, []string{name}}); err != nil {
			return err
		}
	}
	return nil
}

// convertHistory gives the entries the form that the store writes. Those that are in clear
// where anyone may have put them stay as they are: they would then look like the others.
func (s *Store) convertHistory() error {
	names, err := s.files.list(historyName)
	if err != nil {
		return err
	}
	for _, file := range entriesOf(names, s.inClear) {
		former := withoutExtension(file.names[0]) + "." + extension(!s.inClear)
		if !slices.Contains(file.names, former) {
			continue
		}
		if len(file.names) == 1 {
			entry, err := s.readEntry(file)
			if err != nil {
				return err
			}
			if err := s.writeEntry(withoutExtension(former)+"."+extension(s.inClear), entry); err != nil {
				return err
			}
		}
		if err := s.files.remove(former); err != nil {
			return err
		}
	}
	return nil
}
