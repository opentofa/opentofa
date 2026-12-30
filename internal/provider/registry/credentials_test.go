// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const secretToken = "s3cret-token"

func TestTokensOfAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tofa", "credentials.json")
	if tokens, err := ReadTokens(path); err != nil || len(tokens) != 0 {
		t.Errorf("got %d tokens and %v, want none without a file", len(tokens), err)
	}
	for host, token := range map[string]string{"a.example.org": secretToken, "b.example.org:8443": "other"} {
		if err := SaveToken(t.Context(), path, host, token); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("got %v and %v, want a file of its user only", info, err)
	}
	if err := RemoveToken(t.Context(), path, "b.example.org:8443"); err != nil {
		t.Error(err)
	}
	if err := RemoveToken(t.Context(), path, "b.example.org:8443"); !errors.Is(err, ErrNoToken) {
		t.Errorf("got %v, want %v", err, ErrNoToken)
	}
	tokens, err := ReadTokens(path)
	if err != nil || len(tokens) != 1 || tokens["a.example.org"] != secretToken {
		t.Errorf("got %d tokens and %v, want the first one", len(tokens), err)
	}
	if text := fmt.Sprintf("%v %+v %#v %s", tokens, tokens, tokens, tokens); strings.Contains(text, secretToken) {
		t.Errorf("got %s, want no token", text)
	}
	for _, token := range []string{"", "a b", "a\nb", "é"} {
		if err := SaveToken(t.Context(), path, "a.example.org", token); err == nil {
			t.Errorf("%q: got no error", token)
		}
	}

	if err := os.Chmod(path, 0o640); err != nil { //nolint:gosec // This is what is refused.
		t.Fatal(err)
	}
	if _, err := ReadTokens(path); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("got %v, want a file that others read refused", err)
	}
	if err := errors.Join(os.Chmod(path, 0o600), os.WriteFile(path, []byte(`{"credentials": "`+secretToken+`"}`), 0o600)); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadTokens(path); err == nil || strings.Contains(err.Error(), secretToken) {
		t.Errorf("got %v, want an error without the token", err)
	}
}

func TestParseHost(t *testing.T) {
	for text, want := range map[string]string{"Registry.Example.org": "registry.example.org", "127.0.0.1:8443": "127.0.0.1:8443", "": "", "https://a.org": "", "a.org/b": "", "a b": ""} {
		if got, err := ParseHost(text); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: got %q and %v, want %q", text, got, err, want)
		}
	}
}

// TestTokenStaysWithItsRegistry sends the files of a registry to another server, which
// has a token of its own.
func TestTokenStaysWithItsRegistry(t *testing.T) {
	seen := map[string][]string{}
	var elsewhere *httptest.Server
	record := func(name string, r *http.Request) {
		seen[name] = append(seen[name], r.URL.Path+" "+r.Header.Get("Authorization"))
	}
	elsewhere = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("elsewhere", r)
		_, _ = w.Write([]byte("sums"))
	}))
	defer elsewhere.Close()
	registry := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("registry", r)
		switch {
		case r.Header.Get("Authorization") != "Bearer "+secretToken:
			w.WriteHeader(http.StatusUnauthorized)
		case strings.HasPrefix(r.URL.Path, "/.well-known"):
			_, _ = w.Write([]byte(`{"providers.v1": "/v1/"}`))
		case strings.HasSuffix(r.URL.Path, "/moved"):
			http.Redirect(w, r, elsewhere.URL+"/redirected", http.StatusFound)
		default:
			_, _ = w.Write([]byte(`{"download_url": "` + elsewhere.URL + `/archive", "shasums_url": "/moved"}`))
		}
	}))
	defer registry.Close()
	host, other := registry.Listener.Addr().String(), elsewhere.Listener.Addr().String()
	address := Address{Host: host, Namespace: "org", Type: "test"}

	client := NewClient(registry.Client().Transport, Tokens{host: secretToken, other: "another"})
	release, err := client.Release(t.Context(), address, "1.0.0", ThisPlatform)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.File(t.Context(), release, release.SumsURL); err != nil {
		t.Error(err)
	}
	if err := client.Archive(t.Context(), release, io.Discard); err != nil {
		t.Error(err)
	}
	if want := []string{"/redirected ", "/archive "}; strings.Join(seen["elsewhere"], ",") != strings.Join(want, ",") {
		t.Errorf("got %q, want no token for the other server", seen["elsewhere"])
	}
	if len(seen["registry"]) != 3 {
		t.Errorf("got %d requests, want 3 with the token", len(seen["registry"]))
	}

	for _, tokens := range []Tokens{nil, {host: "wrong"}, {other: secretToken}} {
		_, err := NewClient(registry.Client().Transport, tokens).Versions(t.Context(), address)
		if err == nil || !strings.Contains(err.Error(), "run tofa login "+host) || strings.Contains(err.Error(), "wrong") {
			t.Errorf("got %v, want how to give a token", err)
		}
	}
}
