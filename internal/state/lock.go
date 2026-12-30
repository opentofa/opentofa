// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"strings"
	"time"
	"unicode"
)

// ErrLockLost reports that the lock of the command was removed.
var ErrLockLost = errors.New("the lock of this command was removed")

// lockInfo is the content of the lock of a state in a bucket. The object is
// never deleted: a lock that is released is free, so that every change of it
// replaces a version that was read.
type lockInfo struct {
	// ID is the name of the lock, empty when it is free.
	ID     string    `json:"id,omitempty"`
	Holder string    `json:"holder,omitempty"`
	Since  time.Time `json:"since,omitzero"`
	// Nonce makes each free lock in clear another version of the object.
	Nonce string `json:"nonce,omitempty"`
	// sealed tells that it was encrypted.
	sealed bool
}

// heldLock is the lock of this command.
type heldLock struct {
	id string
	// tag is the version of the object, and free the content that releases it.
	tag  string
	free []byte
}

// LockedError tells who holds the lock of a state. It is an ErrLocked.
type LockedError struct {
	Place, ID, Holder string
	Since             time.Time
}

func (e *LockedError) Error() string {
	return fmt.Sprintf("%s is locked by %s since %s. If that command no longer runs, remove its lock: tofa force-unlock %s",
		e.Place, e.Holder, e.Since.Local().Format("2006-01-02 15:04:05 -0700"), e.ID)
}

// Is makes the error an ErrLocked.
func (e *LockedError) Is(target error) bool { return target == ErrLocked }

// Account returns the user of this command and the name of this computer, as it gives
// them.
func Account() string {
	name := "unknown"
	if current, err := user.Current(); err == nil {
		name = current.Username
	}
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	return name + "@" + host
}

// holder names this command.
func holder() string { return fmt.Sprintf("%s (process %d)", Account(), os.Getpid()) }

// readLock returns the lock and its version, both empty when there is none.
func (b *bucketFiles) readLock() (info lockInfo, tag string, err error) {
	sealed, tag, err := b.get(lockName)
	if errors.Is(err, fs.ErrNotExist) {
		return info, "", nil
	}
	if err != nil {
		return info, "", err
	}
	text, err := b.store.openAny(lockName, sealed)
	if err != nil {
		return info, "", err
	}
	if err := json.Unmarshal(text, &info); err != nil {
		return info, "", b.failure(lockName, err)
	}
	info.sealed = isSealed(sealed)
	// Anyone may have written what is in clear, and the messages show it.
	if strings.ContainsFunc(info.ID, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) || !isPrintable(info.Holder) {
		return info, "", b.failure(lockName, errDamaged)
	}
	return info, tag, nil
}

// writeLock returns the content of a lock, encrypted if it is to be sealed.
func (b *bucketFiles) writeLock(info lockInfo, sealed bool) ([]byte, error) {
	if !sealed && info.ID == "" {
		info.Nonce = rand.Text()
	}
	text, err := json.Marshal(info)
	if err != nil || !sealed {
		return text, err
	}
	return b.store.encrypt(text)
}

// without has the next writes go without the lock. They still only replace the state that
// was read.
func (b *bucketFiles) without() error {
	left, err := hasState(b.unsent())
	if err == nil && left {
		err = b.errUnsent()
	}
	b.unlocked = err == nil
	return err
}

func (b *bucketFiles) lock() (unlock func() error, err error) {
	if b.here == "" {
		return nil, errors.New("the state of another configuration is only read")
	}
	// Two commands of this computer do not need the bucket to exclude each other.
	unlockHere, err := b.here.lock()
	if err != nil {
		return nil, err
	}
	left, err := hasState(b.unsent())
	switch {
	case err != nil:
	case left:
		err = b.errUnsent()
	default:
		err = b.take()
	}
	if err != nil {
		return nil, errors.Join(err, unlockHere())
	}
	return func() error { return errors.Join(b.release(), unlockHere()) }, nil
}

// takeAgain takes the lock that a former command left, or the free one.
func (b *bucketFiles) takeAgain(id string) error {
	current, tag, err := b.readLock()
	if err != nil {
		return err
	}
	if current.ID == "" || current.ID != id {
		return b.take()
	}
	free, err := b.writeLock(lockInfo{}, current.sealed)
	if err != nil {
		return err
	}
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.held = &heldLock{id: id, tag: tag, free: free}
	return nil
}

// takes is how many times a command tries to take a lock that others take and free
// at the same time.
const takes = 10

// take takes the lock of the bucket. Another command may take it and free it between
// the time it is read and the time it is replaced: it is then free again.
func (b *bucketFiles) take() (err error) {
	for range takes {
		if err = b.tryTake(); !errors.Is(err, errChanged) {
			return err
		}
	}
	return err
}

// tryTake takes the lock as it is read. The error is errChanged when it changed since
// and nobody holds it.
func (b *bucketFiles) tryTake() error {
	current, tag, err := b.readLock()
	if err != nil {
		return err
	}
	if current.ID != "" {
		return b.locked(current)
	}
	sealed := !b.store.inClear
	if sealed && !current.sealed {
		// A lock made with another key would keep the others out, and so would an
		// encrypted one next to a state in clear.
		if sealed, err = b.checkState(); err != nil {
			return err
		}
	}
	info := lockInfo{ID: rand.Text(), Holder: holder(), Since: time.Now().UTC().Truncate(time.Second)}
	free, errFree := b.writeLock(lockInfo{}, sealed)
	content, errInfo := b.writeLock(info, sealed)
	if err := errors.Join(errFree, errInfo); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	tag, err = b.put(ctx, lockName, content, tag)
	if errors.Is(err, errChanged) {
		if current, _, readErr := b.readLock(); readErr == nil && current.ID != "" {
			return b.locked(current)
		}
	}
	if err != nil {
		return err
	}
	if err := b.probe(ctx, content); err != nil {
		if errors.Is(err, errNoConditions) {
			return errors.Join(err, b.remove(lockName))
		}
		_, releaseErr := b.put(ctx, lockName, free, tag)
		return errors.Join(err, releaseErr)
	}
	b.mutex.Lock()
	b.held = &heldLock{id: info.ID, tag: tag, free: free}
	b.mutex.Unlock()
	return nil
}

func (b *bucketFiles) locked(info lockInfo) error {
	return &LockedError{Place: b.String(), ID: info.ID, Holder: info.Holder, Since: info.Since}
}

// checkState checks that the key reads the state, if there is one, and tells
// whether the state can have an encrypted lock: one in clear cannot, as those who
// share it may have no key.
func (b *bucketFiles) checkState() (sealed bool, err error) {
	content, _, err := b.get(fileName)
	if err == nil {
		_, err = b.store.open(fileName, content)
		return true, err
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	tag, err := b.version(clearName)
	if err == nil && tag != "" && !b.store.trusted {
		err = b.failure(clearName, ErrInClear)
	}
	return tag == "", err
}

// probe checks that the server refuses the writes whose condition is false. It
// asks to replace the lock by itself, which changes nothing if it is done.
func (b *bucketFiles) probe(ctx context.Context, sealed []byte) error {
	for _, wrong := range []condition{ifAbsent, ifVersion(`"00000000000000000000000000000000"`)} {
		_, err := b.send(ctx, lockName, sealed, wrong)
		if err == nil {
			return b.failure(lockName, errNoConditions)
		}
		if !errors.Is(err, errChanged) {
			return err
		}
	}
	return nil
}

// checkLock checks that the lock is still the one of this command. The mutex
// must be locked.
func (b *bucketFiles) checkLock() error {
	if b.unlocked {
		return nil
	}
	if b.held == nil {
		return b.failure(lockName, ErrLockLost)
	}
	tag, err := b.version(lockName)
	if err == nil && tag != b.held.tag {
		err = b.failure(lockName, ErrLockLost)
	}
	return err
}

// release frees the lock, unless it is no longer the one of this command, or
// the state could not be sent: nobody can work on the former one until it is.
func (b *bucketFiles) release() error {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if b.held == nil {
		return nil
	}
	held := b.held
	b.held = nil
	if b.broken != nil && !errors.Is(b.broken, ErrLockLost) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), lastPatience)
	defer cancel()
	_, err := b.put(ctx, lockName, held.free, held.tag)
	if errors.Is(err, errChanged) {
		return b.failure(lockName, ErrLockLost)
	}
	if err != nil {
		return fmt.Errorf("%w. The state stays locked: once the server answers, run tofa force-unlock %s", err, held.id)
	}
	return nil
}

// Unlock removes the lock that a command which no longer runs left, given its
// ID. Only a state in a bucket needs it: the lock of a local one ends with its
// command.
func (s *Store) Unlock(id string) error {
	b, ok := s.files.(*bucketFiles)
	if !ok {
		return errors.New("the state is on this computer: its lock ends with the command that holds it")
	}
	info, tag, err := b.readLock()
	if err != nil {
		return err
	}
	if info.ID == "" {
		return fmt.Errorf("%s is not locked", b)
	}
	if info.ID != id {
		return fmt.Errorf("this is not the ID of the lock: %w", b.locked(info))
	}
	free, err := b.writeLock(lockInfo{}, info.sealed)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	_, err = b.put(ctx, lockName, free, tag)
	return err
}
