// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
)

// The state is saved on this computer before it is sent to its bucket, and
// deleted from there once it has arrived: whatever happens in between, the
// changes that were made are not forgotten.
const (
	unsentName     = "unsent"
	unsentInfoName = "info.json"
)

// ErrUnsent reports that a former command could not send its state.
var ErrUnsent = errors.New("the changes made by a former command are only saved on this computer")

// UnsentError reports a state that is only on this computer.
type UnsentError struct {
	// Place is where the state could not be sent, and Directory where it is.
	Place, Directory string
	Err              error
}

func (e *UnsentError) Error() string {
	return fmt.Sprintf("the state could not be sent to %s: %s. It is kept in %s: send it with tofa push. Until then, it stays locked", e.Place, e.Err, e.Directory)
}

func (e *UnsentError) Unwrap() error { return e.Err }

// unsentInfo tells what an unsent state replaces.
type unsentInfo struct {
	Place Bucket `json:"place"`
	// Tag is the version to replace, empty when there was none.
	Tag string `json:"tag"`
	// Lock is the ID of the lock of the command.
	Lock string `json:"lock"`
	// Sent holds the SHA-256 sums of the states, as they were written, that the command
	// tried to send: one of them may have arrived without an answer.
	Sent []string `json:"sent"`
}

func (b *bucketFiles) unsent() localFiles { return localFiles(b.here.path(unsentName)) }

// hasUnsent tells whether a former command left a state here. One that another
// command of this computer is sending is not.
func (b *bucketFiles) hasUnsent() (bool, error) {
	if b.here == "" {
		return false, nil
	}
	found, err := hasState(b.unsent())
	if err != nil || !found {
		return false, err
	}
	unlock, err := b.here.lock()
	if errors.Is(err, ErrLocked) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// The other command may have ended in the meantime.
	found, err = hasState(b.unsent())
	return found, errors.Join(err, unlock())
}

func (b *bucketFiles) errUnsent() error {
	return fmt.Errorf("%w, in %s: send them with tofa push", ErrUnsent, string(b.unsent()))
}

// keep saves a state here before it is sent.
func (b *bucketFiles) keep(name string, content []byte) error {
	sum := sha256.Sum256(content)
	b.sent = append(b.sent, hex.EncodeToString(sum[:]))
	info := unsentInfo{Place: b.Bucket, Tag: b.tag, Sent: b.sent}
	if b.held != nil {
		info.Lock = b.held.id
	}
	text, err := json.Marshal(info)
	if err != nil {
		return err
	}
	if err := b.unsent().write(unsentInfoName, text); err != nil {
		return err
	}
	return b.unsent().write(name, content)
}

// forget deletes what is saved here, once it has arrived.
func (b *bucketFiles) forget() error {
	b.sent, b.waiting, b.broken = nil, nil, nil
	if err := errors.Join(b.unsent().remove(fileName), b.unsent().remove(clearName)); err != nil {
		return err
	}
	return os.RemoveAll(string(b.unsent()))
}

// writeState sends a state, which stays here when it does not arrive.
func (b *bucketFiles) writeState(name string, content []byte) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if b.direct {
		return b.sendState(name, content)
	}
	keepErr := b.keep(name, content)
	err := b.sendState(name, content)
	if err == nil {
		return b.forget()
	}
	b.broken = err
	if keepErr != nil {
		return errors.Join(err, fmt.Errorf("the state is not saved here either: %w", keepErr))
	}
	return &UnsentError{Place: b.String(), Directory: string(b.unsent()), Err: err}
}

// sendState sends a state after the contents that wait for it.
func (b *bucketFiles) sendState(name string, content []byte) error {
	if err := b.checkLock(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	for len(b.waiting) > 0 {
		text, err := b.unsent().read(b.waiting[0])
		if err != nil {
			return err
		}
		if _, err := b.send(ctx, b.waiting[0], text, always); err != nil {
			return err
		}
		b.waiting = b.waiting[1:]
	}
	tag, err := b.put(ctx, name, content, b.tag)
	if errors.Is(err, errChanged) {
		// It may be a former state of this command, whose answer was lost.
		current, found, getErr := b.get(name)
		if getErr != nil {
			return errors.Join(err, getErr)
		}
		sum := sha256.Sum256(current)
		if !slices.Contains(b.sent, hex.EncodeToString(sum[:])) {
			return err
		}
		tag, err = b.put(ctx, name, content, found)
	}
	if err == nil {
		b.tag = tag
	}
	return err
}

// writeContent sends a content, or keeps it here until the state is sent.
func (b *bucketFiles) writeContent(name string, content []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	_, err := b.send(ctx, name, content, always)
	if err == nil || b.direct {
		return err
	}
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if keepErr := b.unsent().write(name, content); keepErr != nil {
		return errors.Join(err, keepErr)
	}
	b.waiting, b.broken = append(b.waiting, name), err
	return nil
}

// add sends a file that no state names. Once a state could not be sent, it waits here
// with it.
func (b *bucketFiles) add(name string, content []byte) error {
	b.mutex.Lock()
	if b.broken != nil && !b.direct {
		defer b.mutex.Unlock()
		if !slices.Contains(b.waiting, name) {
			b.waiting = append(b.waiting, name)
		}
		return b.unsent().write(name, content)
	}
	b.mutex.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	_, err := b.send(ctx, name, content, always)
	return err
}

// isWaiting tells whether a content is only here.
func (b *bucketFiles) isWaiting(name string) bool {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return slices.Contains(b.waiting, name)
}

func (b *bucketFiles) ready() error {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if b.broken != nil {
		return errors.New("the state of the former changes could not be sent")
	}
	return b.checkLock()
}

// Ready tells whether a change can be saved, before it is made: the lock is
// still held and the former changes are saved.
func (s *Store) Ready() error { return s.files.ready() }

// Push sends the state that a former command could not send, unless another
// command changed the one of the bucket since.
func (s *Store) Push() (err error) {
	b, ok := s.files.(*bucketFiles)
	if !ok {
		return errors.New("the state is on this computer: there is nothing to send")
	}
	unlock, err := b.here.lock()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	// It is sent in the form that the former command gave it.
	name := fileName
	content, err := b.unsent().read(name)
	if errors.Is(err, fs.ErrNotExist) {
		name = clearName
		content, err = b.unsent().read(name)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("there is nothing to send: the bucket has the last state")
	}
	if err != nil {
		return err
	}
	text, err := b.unsent().read(unsentInfoName)
	if err != nil {
		return err
	}
	var info unsentInfo
	if err := json.Unmarshal(text, &info); err != nil {
		return fmt.Errorf("%s: %w", b.unsent().path(unsentInfoName), err)
	}
	if info.Place != b.Bucket {
		return fmt.Errorf("the unsent state is the one of %s, not of %s", info.Place, b)
	}
	var waiting []string
	for _, directory := range []string{contentsName, historyName} {
		names, err := b.unsent().list(directory)
		if err != nil {
			return err
		}
		waiting = append(waiting, names...)
	}
	if err := b.takeAgain(info.Lock); err != nil {
		return err
	}
	b.mutex.Lock()
	b.tag, b.sent, b.waiting = info.Tag, info.Sent, waiting
	err = b.sendState(name, content)
	if err == nil {
		err = b.forget()
	}
	b.mutex.Unlock()
	switch {
	case errors.Is(err, errChanged):
		err = fmt.Errorf("%w since the unsent changes were made. What they did is on the machines, and only %s tells it: delete it to give it up, then plan again", err, string(b.unsent()))
	case err != nil:
		// The lock still keeps the others from working on the former state.
		return err
	}
	return errors.Join(err, b.release())
}
