// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state_test

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

// changes are those of a command that makes one, before its end and after it.
func changes(result state.Result) []state.EntryChange {
	return []state.EntryChange{{Address: "file.a", Host: "web1", Action: "create", Result: result}}
}

// record saves a content as apply does, with an entry in the history.
func (p *place) record(bucket *state.Bucket, command string) {
	p.Helper()
	store := p.open(bucket)
	unlock := lock(p.T, store)
	recorded := read(p.T, store)
	store.Describe(state.Entry{Command: command, Account: "me@here", Changes: changes("")})
	_, err := save(store, recorded, "file.a", command)
	if err := errors.Join(err, store.End(state.Done, changes(state.Done)), unlock()); err != nil {
		p.Fatal(err)
	}
}

// history returns the entries as short texts, the last one first.
func (p *place) history(bucket *state.Bucket, last int) []string {
	p.Helper()
	entries, unread, err := p.open(bucket).History(last)
	if err := errors.Join(append(unread, err)...); err != nil {
		p.Error(err)
	}
	return short(entries)
}

func short(entries []*state.Entry) []string {
	list := []string{}
	for _, one := range entries {
		text := fmt.Sprintf("%d %s %d-%d %s", one.Number, one.Command, one.SerialBefore, one.Serial, one.Result)
		for _, change := range one.Changes {
			text += " " + change.Address + "=" + string(change.Result)
		}
		list = append(list, text)
	}
	return list
}

func wantHistory(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got the history\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestHistory(t *testing.T) {
	for _, name := range []string{"local", "bucket"} {
		for _, inClear := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, in clear: %v", name, inClear), func(t *testing.T) {
				p := newPlace(t)
				p.inClear = inClear
				bucket := places(p)[name]
				wantHistory(t, p.history(bucket, 9))
				p.record(bucket, "first")
				p.record(bucket, "second")
				// A command that tells nothing, as those of an older version.
				p.apply(bucket, "file.a", "other")
				p.record(bucket, "third")
				wantHistory(t, p.history(bucket, 9), "3 third 3-4 done file.a=done", "2 second 1-2 done file.a=done", "1 first 0-1 done file.a=done")
				wantHistory(t, p.history(bucket, 1), "3 third 3-4 done file.a=done")
				for name, text := range p.saved(bucket) {
					if strings.HasPrefix(name, "history/") && strings.Contains(text, "web1") != inClear {
						t.Errorf("%s: got %q, want it in clear: %v", name, text, inClear)
					}
				}
			})
		}
	}
}

// TestHistoryOfAKilledCommand looks at the history while a command works, which is also
// what it leaves when it is killed.
func TestHistoryOfAKilledCommand(t *testing.T) {
	for _, name := range []string{"local", "bucket"} {
		t.Run(name, func(t *testing.T) {
			p := newPlace(t)
			bucket := places(p)[name]
			store := p.open(bucket)
			unlock := lock(t, store)
			recorded := read(t, store)
			store.Describe(state.Entry{Command: "apply", Changes: changes("")})
			if err := store.Begin(); err != nil {
				t.Fatal(err)
			}
			wantHistory(t, p.history(bucket, 9), "1 apply 0-0  file.a=")
			state.SaveProgressEvery(t, 0)
			store.Tell(changes(state.Done)[0])
			if _, err := save(store, recorded, "file.a", "a"); err != nil {
				t.Fatal(err)
			}
			wantHistory(t, p.history(bucket, 9), "1 apply 0-1  file.a=done")
			if err := unlock(); err != nil {
				t.Fatal(err)
			}
			p.record(bucket, "next")
			wantHistory(t, p.history(bucket, 9), "2 next 1-2 done file.a=done", "1 apply 0-1  file.a=done")
		})
	}
}

// TestNothingChangesWithoutHistory refuses to change what could not be told.
func TestNothingChangesWithoutHistory(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	p.record(&bucket, "first")
	for name, method := range map[string]string{"write": http.MethodPut, "read": http.MethodGet} {
		t.Run(name, func(t *testing.T) {
			store := p.open(&bucket)
			unlock := lock(t, store)
			recorded := read(t, store)
			p.server.Answers(func(r *http.Request, name string) statetest.Answer {
				if r.Method == method && strings.Contains(name+r.URL.RawQuery, "history") {
					return statetest.Denied
				}
				return statetest.Normal
			})
			store.Describe(state.Entry{Command: "second"})
			wantError(t, store.Begin(), "nothing was changed")
			_, err := save(store, recorded, "file.b", "b")
			wantError(t, err, "nothing was changed")
			p.server.Answers(nil)
			if err := unlock(); err != nil {
				t.Fatal(err)
			}
			if got := read(t, p.open(&bucket)); got.Resources["file.b"] != nil || got.Serial != 1 {
				t.Errorf("got %+v, want the former state", got)
			}
		})
	}
}

func TestHistoryIsBounded(t *testing.T) {
	p := newPlace(t)
	p.inClear = true
	for range 2 {
		p.record(nil, "apply")
	}
	names, err := filepath.Glob(filepath.Join(p.dir, ".tofa", "history", "*.json"))
	if err != nil || len(names) != 2 {
		t.Fatalf("got %v and %v, want two entries", names, err)
	}
	text, err := os.ReadFile(names[1])
	if err != nil {
		t.Fatal(err)
	}
	for i := 3; i <= state.MaxEntries; i++ {
		text := strings.Replace(string(text), `"number": 2`, fmt.Sprintf(`"number": %d`, i), 1)
		if err := os.WriteFile(filepath.Join(filepath.Dir(names[0]), fmt.Sprintf("%08d-AAAAAAAA.json", i)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p.record(nil, "last")
	got := p.history(nil, state.MaxEntries+9)
	if len(got) != state.MaxEntries || !strings.HasPrefix(got[0], "501 last ") || !strings.HasPrefix(got[len(got)-1], "2 apply ") {
		t.Errorf("got %d entries, from %q to %q", len(got), got[0], got[len(got)-1])
	}
}

// TestHistoryAfterALostNetwork sends the entry with the state that waits.
func TestHistoryAfterALostNetwork(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	store := p.open(&bucket)
	unlock := lock(t, store)
	recorded := read(t, store)
	store.Describe(state.Entry{Command: "apply", Changes: changes("")})
	if _, err := save(store, recorded, "file.a", "a"); err != nil {
		t.Fatal(err)
	}
	p.server.Always(statetest.Down)
	_, err := save(store, recorded, "file.b", "b")
	var unsent *state.UnsentError
	if !errors.As(err, &unsent) {
		t.Fatalf("got %v, want an unsent state", err)
	}
	if err := errors.Join(store.End(state.Failed, changes(state.Failed)), unlock()); err != nil {
		t.Fatal(err)
	}
	p.server.Answers(nil)
	const ended = "1 apply 0-2 failed file.a=failed"
	wantHistory(t, p.history(&bucket, 9), ended)
	other := &place{T: t, server: p.server, dir: t.TempDir(), key: p.key}
	wantHistory(t, other.history(&bucket, 9), "1 apply 0-0  file.a=")
	if err := p.open(&bucket).Push(); err != nil {
		t.Fatal(err)
	}
	wantHistory(t, other.history(&bucket, 9), ended)
	if got := read(t, other.open(&bucket)); got.Serial != 2 {
		t.Errorf("got the state %d, want the one that the history tells", got.Serial)
	}
}

// TestHistoryIsMovedAndConverted keeps it with the state, in its form.
func TestHistoryIsMovedAndConverted(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	p.record(nil, "first")
	const first = "1 first 0-1 done file.a=done"
	move := func(to *state.Bucket, inClear bool) {
		t.Helper()
		p.inClear = inClear
		if _, _, err := state.Move(p.dir, p.key, to, inClear, state.Entry{Command: "migrate"}, nil); err != nil {
			t.Fatal(err)
		}
		for _, one := range []*state.Bucket{nil, &bucket} {
			for name, text := range p.saved(one) {
				if !strings.HasPrefix(name, "history/") {
					continue
				}
				if (one == nil) != (to == nil) {
					t.Errorf("%s is left in the former place", name)
				}
				if sealed := strings.HasPrefix(text, "age-encryption.org/"); sealed == inClear || strings.HasSuffix(name, ".json") != inClear {
					t.Errorf("%s: got it encrypted: %v, want it in clear: %v", name, sealed, inClear)
				}
			}
		}
	}
	move(&bucket, false)
	wantHistory(t, p.history(&bucket, 9), "2 migrate 1-2 done", first)
	move(&bucket, true)
	wantHistory(t, p.history(&bucket, 9), "3 migrate 2-2 done", "2 migrate 1-2 done", first)
	move(&bucket, false)
	move(nil, true)
	wantHistory(t, p.history(nil, 9), "5 migrate 2-3 done", "4 migrate 2-2 done", "3 migrate 2-2 done", "2 migrate 1-2 done", first)
	// A command does it too.
	p.inClear = false
	p.record(nil, "apply")
	for name := range p.saved(nil) {
		if strings.HasSuffix(name, ".json") {
			t.Errorf("%s is left in clear", name)
		}
	}
	if got := p.history(nil, 9); len(got) != 6 || got[5] != first {
		t.Errorf("got %q, want all the entries", got)
	}
}

// TestForgedHistory tells the entries that whoever writes in the bucket can make.
func TestForgedHistory(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	p.record(&bucket, "first")
	p.record(&bucket, "second")
	var names []string
	for name := range p.server.Objects() {
		if strings.HasPrefix(name, "web/history/") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	forged := `{"format": 1, "number": 7, "command": "forged", "changes": []}`
	tests := map[string]struct{ name, text, want string }{
		"in clear":           {"web/history/00000007-AAAAAAAA.json", forged, "is not encrypted"},
		"in clear as sealed": {"web/history/00000007-AAAAAAAA.age", forged, "is not encrypted"},
		"another name":       {"web/history/00000007-AAAAAAAA.age", string(p.server.Objects()[names[0]]), "under the name of another one"},
		"damaged":            {"web/history/00000007-AAAAAAAA.age", string(p.server.Objects()[names[0]][:300]), "00000007"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			// The cases come in any order.
			p.server.Remove("web/history/00000007-AAAAAAAA.json")
			p.server.Remove("web/history/00000007-AAAAAAAA.age")
			p.server.Put(test.name, []byte(test.text))
			entries, unread, err := p.open(&bucket).History(9)
			if err != nil {
				t.Fatal(err)
			}
			wantError(t, errors.Join(unread...), test.want)
			wantHistory(t, short(entries), "2 second 1-2 done file.a=done", "1 first 0-1 done file.a=done")
		})
	}
	// Nothing makes them look like the others.
	p.server.Put("web/history/00000007-AAAAAAAA.json", []byte(forged))
	p.server.Put("web/state.json", []byte("{}"))
	p.record(&bucket, "next")
	if got := string(p.server.Objects()["web/history/00000007-AAAAAAAA.json"]); got != forged {
		t.Errorf("got %q, want it as it was", got)
	}
}

func TestDroppedHistory(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	p.record(&bucket, "first")
	store := p.open(&bucket)
	unlock := lock(t, store)
	if err := errors.Join(store.Drop(), unlock()); err != nil {
		t.Fatal(err)
	}
	if files := p.saved(&bucket); len(files) > 0 {
		t.Errorf("got %v, want nothing left", files)
	}
}

func TestEdited(t *testing.T) {
	before := &state.State{
		Resources: map[string]*state.Resource{
			"file.a":    {Type: "file", Host: "web1"},
			"file.b":    {Type: "file", Host: "web1", DependsOn: []string{"file.a"}},
			"file.c":    {Type: "file", Tainted: true},
			"file.d":    {Type: "file"},
			"file.gone": {Type: "file", Host: "web2"},
		},
		Objects:         map[string]*state.Object{"x.a": {Provider: "x"}, "x.b": {Provider: "x", Unfinished: true}},
		Actions:         map[string]*state.Action{"action.command.a": {Resource: state.Resource{Host: "web1"}, Triggers: []string{"file.a"}}},
		Outputs:         map[string]*state.Output{"o": {Sensitive: true}},
		UnfinishedHosts: map[string]bool{"web3": true},
	}
	next, err := before.Clone()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := next.Move("file.a", "file.new"); err != nil {
		t.Fatal(err)
	}
	next.Resources["file.c"].Tainted, next.Resources["file.d"].Tainted = false, true
	delete(next.Resources, "file.gone")
	next.Resources["file.more"] = &state.Resource{Type: "file"}
	next.Objects["x.a"].Provider, next.Objects["x.b"].Unfinished = "y", false
	next.Outputs, next.UnfinishedHosts = nil, nil
	changes, err := before.Edited(next)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, one := range changes {
		got = append(got, strings.Join([]string{one.Address, one.Former, one.Host, one.Action}, ","))
	}
	want := []string{"file.new,file.a,web1,rename", "file.c,,,untaint", "file.d,,,taint", "file.gone,,web2,forget", "file.more,,,adopt", "host.web3,,web3,forget", "output.o,,,forget", "x.a,,,refresh", "x.b,,,untaint"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
