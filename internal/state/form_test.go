// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state_test

import (
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

// saved returns the files of the state by name, on this computer or in a bucket,
// without the locks, which are not kept.
func (p *place) saved(bucket *state.Bucket) map[string]string {
	p.Helper()
	found := map[string]string{}
	if bucket != nil {
		for name, content := range p.server.Objects() {
			if name, ok := strings.CutPrefix(name, bucket.Path+"/"); ok && name != "lock" {
				found[name] = string(content)
			}
		}
		return found
	}
	root := filepath.Join(p.dir, state.Directory)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o077 != 0 {
			p.Errorf("%s: others can access it: %v", path, info.Mode())
		}
		if entry.IsDir() || entry.Name() == "lock" || entry.Name() == "bucket.json" {
			return nil
		}
		text, err := os.ReadFile(path)
		found[strings.TrimPrefix(path, root+"/")] = string(text)
		return err
	})
	if err != nil {
		p.Fatal(err)
	}
	return found
}

// wantForm checks that there are a state and its contents, all in one form.
func (p *place) wantForm(bucket *state.Bucket, inClear bool, contents int) {
	p.Helper()
	files := p.saved(bucket)
	delete(files, "moved")
	if len(files) != contents+1 {
		p.Errorf("got %d files, want a state and %d contents", len(files), contents)
	}
	for name, text := range files {
		if sealed := strings.HasPrefix(text, "age-encryption.org/"); sealed == inClear {
			p.Errorf("%s: got it encrypted: %v, want the state in clear: %v", name, sealed, inClear)
		}
	}
	if text := files["state.json"]; inClear && !strings.Contains(text, "\n    \"file.a\": {\n") {
		p.Errorf("got %q, want a state that can be read", text)
	}
}

func (p *place) wantNoKey() {
	p.Helper()
	if _, err := os.Stat(p.key); !errors.Is(err, fs.ErrNotExist) {
		p.Errorf("got %v, want no key", err)
	}
}

// places are those of a state: this computer and a bucket.
func places(p *place) map[string]*state.Bucket {
	bucket := p.server.Bucket("web")
	return map[string]*state.Bucket{"local": nil, "bucket": &bucket}
}

func TestStateInClear(t *testing.T) {
	for _, name := range []string{"local", "bucket"} {
		t.Run(name, func(t *testing.T) {
			p := newPlace(t)
			p.inClear = true
			bucket := places(p)[name]
			digest := p.apply(bucket, "file.a", secret)
			p.want(bucket, "file.a", digest, secret)
			p.wantForm(bucket, true, 1)
			if got := p.saved(bucket)["contents/"+digest]; got != secret {
				t.Errorf("got the content %q, want it as it is", got)
			}
			if store := p.open(bucket); store.Notice() != "" {
				t.Errorf("got %q, want nothing to tell", store.Notice())
			}
			p.wantNoKey()
		})
	}
}

// TestConversion changes the form of a state that has several contents, and back.
func TestConversion(t *testing.T) {
	for _, name := range []string{"local", "bucket"} {
		t.Run(name, func(t *testing.T) {
			p := newPlace(t)
			bucket := places(p)[name]
			a, b := p.apply(bucket, "file.a", secret), p.apply(bucket, "file.b", "b")
			for _, inClear := range []bool{true, false, true} {
				p.inClear = inClear
				store := p.open(bucket)
				unlock := lock(t, store)
				recorded := read(t, store)
				want := "will be encrypted"
				if inClear {
					want = "will be written in clear"
				}
				if got := store.Notice(); !strings.Contains(got, want) {
					t.Errorf("got %q, want %q in it", got, want)
				}
				if err := errors.Join(store.Prune(recorded), unlock()); err != nil {
					t.Fatal(err)
				}
				p.wantForm(bucket, inClear, 2)
				p.want(bucket, "file.a", a, secret)
				p.want(bucket, "file.b", b, "b")
			}
			// Nothing needs the key any more.
			if err := os.Remove(p.key); err != nil {
				t.Fatal(err)
			}
			p.apply(bucket, "file.c", "c")
			p.wantNoKey()
		})
	}
}

// TestInterruptedConversion loses the access to the bucket after each request in
// turn: the state can always be read, and the conversion be done again.
func TestInterruptedConversion(t *testing.T) {
	for _, inClear := range []bool{true, false} {
		for limit := 1; ; limit++ {
			p := newPlace(t)
			bucket := p.server.Bucket("web")
			p.inClear = !inClear
			digest := p.apply(&bucket, "file.a", secret)
			p.inClear = inClear
			store := p.open(&bucket)
			unlock := lock(t, store)
			recorded := read(t, store)
			count := 0
			p.server.Answers(func(*http.Request, string) statetest.Answer {
				if count++; count > limit {
					return statetest.Denied
				}
				return statetest.Normal
			})
			recorded.Resources["file.b"] = &state.Resource{Type: "file"}
			err := store.Write(recorded)
			p.server.Answers(nil)
			if err := unlock(); err != nil {
				t.Fatal(err)
			}
			if err == nil {
				if limit < 6 {
					t.Errorf("the conversion took %d requests, want more", limit)
				}
				break
			}
			var unsent *state.UnsentError
			if errors.As(err, &unsent) {
				// The conversion was done, and the change waits.
				if err := p.open(&bucket).Push(); err != nil {
					t.Fatal(err)
				}
			}
			for _, form := range []bool{!inClear, inClear} {
				p.inClear = form
				p.want(&bucket, "file.a", digest, secret)
			}
			store = p.open(&bucket)
			unlock = lock(t, store)
			if err := errors.Join(store.Prune(read(t, store)), unlock()); err != nil {
				t.Fatalf("in clear %v, %d requests: %v", inClear, limit, err)
			}
			p.wantForm(&bucket, inClear, 1)
			p.want(&bucket, "file.a", digest, secret)
		}
	}
}

// TestClearStateIsNotTrusted puts a state in clear where a computer that never saw
// it so expects an encrypted one.
func TestClearStateIsNotTrusted(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	p.inClear = true
	digest := p.apply(&bucket, "file.a", secret)
	other := &place{T: t, server: p.server, dir: t.TempDir(), key: p.key}
	store := other.open(&bucket)
	_, readErr := store.Read()
	_, lockErr := store.Lock()
	for _, err := range []error{readErr, lockErr} {
		if !errors.Is(err, state.ErrInClear) {
			t.Errorf("got %v, want %v", err, state.ErrInClear)
		}
	}
	reader, err := state.ReadBucket(p.key, bucket)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Read(); !errors.Is(err, state.ErrInClear) {
		t.Errorf("got %v, want %v", err, state.ErrInClear)
	}
	reader.InClear()
	read(t, reader)
	p.want(&bucket, "file.a", digest, secret)
	p.wantNoKey()

	// It is encrypted when it is asked.
	if err := other.move(&bucket); err != nil {
		t.Fatal(err)
	}
	other.wantForm(&bucket, false, 1)
	other.want(&bucket, "file.a", digest, secret)
	// An encrypted state is read whatever is next to it.
	p.server.Put("web/state.json", []byte(`{"format": 1}`))
	other.want(&bucket, "file.a", digest, secret)
	other.apply(&bucket, "file.b", "b")
	if _, left := p.server.Objects()["web/state.json"]; left {
		t.Error("the state in clear is left")
	}
}

// TestEncryptedAgain has the computer that left the state in clear encrypt it.
func TestEncryptedAgain(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	p.inClear = true
	p.apply(&bucket, "file.a", secret)
	p.inClear = false
	store := p.open(&bucket)
	unlock := lock(t, store)
	// Those who still share it in clear can read who holds it.
	p.inClear = true
	other := &place{T: t, server: p.server, dir: t.TempDir(), key: newKey(t), inClear: true}
	if _, err := other.open(&bucket).Lock(); !errors.Is(err, state.ErrLocked) {
		t.Errorf("got %v, want %v", err, state.ErrLocked)
	}
	if err := errors.Join(store.Prune(read(t, store)), unlock()); err != nil {
		t.Fatal(err)
	}
	p.wantForm(&bucket, false, 1)
	// It no longer trusts one in clear.
	p.inClear = false
	p.server.Put("web/state.json", []byte(`{"format": 1}`))
	if err := deleteObject(p, &bucket); err != nil {
		t.Fatal(err)
	}
	if _, err := p.open(&bucket).Read(); !errors.Is(err, state.ErrInClear) {
		t.Errorf("got %v, want %v", err, state.ErrInClear)
	}
}

// deleteObject deletes the encrypted state, as someone who can write in the bucket.
func deleteObject(p *place, bucket *state.Bucket) error {
	request, err := http.NewRequest(http.MethodDelete, p.server.URL+"/"+bucket.Bucket+"/"+bucket.Path+"/state.age", nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=test/")
	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	return answer.Body.Close()
}

// TestMoveChangesTheForm moves a state in the four combinations of forms, then
// changes its form where it is.
func TestMoveChangesTheForm(t *testing.T) {
	for _, before := range []bool{false, true} {
		for _, after := range []bool{false, true} {
			for way := range 3 {
				p := newPlace(t)
				first, second := p.server.Bucket("first"), p.server.Bucket("second")
				stops := []*state.Bucket{nil, &first, &second, nil}
				from, to := stops[way], stops[way+1]
				p.inClear = before
				digest := p.apply(from, "file.a", secret)
				for _, inClear := range []bool{after, !after} {
					p.inClear = inClear
					if err := p.move(to); err != nil {
						t.Fatal(err)
					}
					p.want(to, "file.a", digest, secret)
					p.wantForm(to, inClear, 1)
					wantError(t, p.move(to), "is already")
				}
				left := p.saved(from)
				delete(left, "moved")
				if len(left) > 0 {
					t.Errorf("got %v, want nothing left in the former place", left)
				}
			}
		}
	}
}

func TestPushInClear(t *testing.T) {
	for _, flipped := range []bool{false, true} {
		p := newPlace(t)
		p.inClear = true
		bucket := p.server.Bucket("web/prod")
		if err := lock(t, p.open(&bucket))(); err != nil {
			t.Fatal(err)
		}
		digest := p.lose(func(*http.Request, string) statetest.Answer { return statetest.Down })
		if text, err := os.ReadFile(filepath.Join(p.unsent(), "state.json")); err != nil || !bytes.Contains(text, []byte("\n    \"file.b\": {")) {
			t.Errorf("got %q (%v), want the state in clear", text, err)
		}
		p.refused(p.command())
		p.wantNoKey()
		p.inClear = !flipped
		if err := p.command().Push(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p.unsent()); !os.IsNotExist(err) {
			t.Errorf("got %v, want nothing left here", err)
		}
		p.wantNoKey()
		p.want(&bucket, "file.b", digest, secret)
	}
}

func TestLockInClear(t *testing.T) {
	server, key := statetest.New(t), newKey(t)
	first, second := computer(t, server, key), computer(t, server, key)
	first.InClear()
	second.InClear()
	unlock := lock(t, first)
	for _, name := range []string{"encrypted", "in clear"} {
		other := computer(t, server, key)
		if name == "in clear" {
			other = second
		}
		_, err := other.Lock()
		var locked *state.LockedError
		if !errors.As(err, &locked) || !strings.Contains(err.Error(), "(process ") {
			t.Fatalf("%s: got %v, want who holds the lock", name, err)
		}
		if name == "in clear" {
			if err := other.Unlock(locked.ID); err != nil {
				t.Fatal(err)
			}
			if err := first.Ready(); !errors.Is(err, state.ErrLockLost) {
				t.Errorf("got %v, want %v", err, state.ErrLockLost)
			}
			if err := unlock(); !errors.Is(err, state.ErrLockLost) {
				t.Errorf("got %v, want %v", err, state.ErrLockLost)
			}
		}
	}
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Errorf("got %v, want no key", err)
	}
	// The text of a lock in clear goes to the screen.
	for _, forged := range []string{`{"id":"a","holder":"\u001b[2J"}`, `{"id":"a; reboot","holder":"b"}`} {
		server.Put("web/prod/lock", []byte(forged))
		if _, err := second.Lock(); err == nil || errors.Is(err, state.ErrLocked) {
			t.Errorf("%s: got %v, want a refusal", forged, err)
		}
	}
}

// TestFormerPlaceInClear reads where a state went, which goes to the screen too.
func TestFormerPlaceInClear(t *testing.T) {
	p := newPlace(t)
	p.inClear = true
	first, second := p.server.Bucket("first"), p.server.Bucket("second")
	p.apply(&first, "file.a", "a")
	if err := p.move(&second); err != nil {
		t.Fatal(err)
	}
	other := &place{T: t, server: p.server, dir: t.TempDir(), key: p.key}
	for _, inClear := range []bool{true, false} {
		other.inClear = inClear
		_, err := other.open(&first).Read()
		wantError(t, err, "it was moved, and is now in s3://states/second")
	}
	p.server.Put("first/moved", []byte("\x1b[2J"))
	_, err := other.open(&first).Read()
	wantError(t, err, "is not what tofa writes")
}

// TestInterruptedMoveKeepsTheFormerForm loses the former place once the new one has
// the state in clear: this computer still expects an encrypted one in the former.
func TestInterruptedMoveKeepsTheFormerForm(t *testing.T) {
	p := newPlace(t)
	first, second := p.server.Bucket("first"), p.server.Bucket("second")
	digest := p.apply(&first, "file.a", secret)
	p.server.Answers(func(_ *http.Request, name string) statetest.Answer {
		if name == "first/moved" {
			return statetest.Denied
		}
		return statetest.Normal
	})
	p.inClear = true
	wantError(t, p.move(&second), "403")
	p.server.Answers(nil)
	text, err := os.ReadFile(filepath.Join(p.dir, state.Directory, "bucket.json"))
	if err != nil || !bytes.Contains(text, []byte("first")) || bytes.Contains(text, []byte("clear")) {
		t.Errorf("got %s (%v), want the former place as it was", text, err)
	}
	if err := p.move(&second); err != nil {
		t.Fatal(err)
	}
	p.want(&second, "file.a", digest, secret)
	p.wantForm(&second, true, 1)
}
