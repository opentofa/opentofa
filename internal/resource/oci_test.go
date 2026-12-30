// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const ociToken = "secret.token-of/the+registry="

// ociRegistry is a registry with one file, in owner/name, which it asks a token for
// and keeps on another server.
type ociRegistry struct {
	registry, storage *httptest.Server
	content           string
	// realm replaces the address that gives the tokens, and answer what it gives.
	realm, answer string
	// moved replaces the address of the storage.
	moved string
	// scopes and leaked hold what was asked for the tokens, and the tokens that the
	// storage got.
	scopes, leaked []string
}

func newOCIRegistry(t *testing.T, content string) *ociRegistry {
	t.Helper()
	r := &ociRegistry{content: content, answer: `{"token":"` + ociToken + `"}`}
	r.storage = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if got := request.Header.Get("Authorization"); got != "" {
			r.leaked = append(r.leaked, got)
		}
		_, _ = fmt.Fprint(w, r.content)
	}))
	t.Cleanup(r.storage.Close)
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, request *http.Request) {
		r.scopes = append(r.scopes, request.URL.Query().Get("service")+" "+request.URL.Query().Get("scope"))
		_, _ = fmt.Fprint(w, r.answer)
	})
	mux.HandleFunc("/v2/owner/name/blobs/", func(w http.ResponseWriter, request *http.Request) {
		switch {
		case request.Header.Get("Authorization") != "Bearer "+ociToken:
			realm := r.realm
			if realm == "" {
				realm = r.registry.URL + "/token"
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+realm+`",service="the registry",scope="repository:owner/name:pull,push"`)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, "a longer answer than the file, which must not stay in it")
		case !strings.HasSuffix(request.URL.Path, "/sha256:"+sumText(t, r.content)):
			w.WriteHeader(http.StatusNotFound)
		default:
			to := r.moved
			if to == "" {
				to = r.storage.URL + "/file?signature=a%22b"
			}
			w.Header().Set("Location", to)
			w.WriteHeader(http.StatusTemporaryRedirect)
		}
	})
	r.registry = httptest.NewServer(mux)
	t.Cleanup(r.registry.Close)
	return r
}

func (r *ociRegistry) address() string {
	return strings.Replace(r.registry.URL, "http://", ociScheme, 1) + "/owner/name"
}

func sumText(t *testing.T, text string) string {
	t.Helper()
	sum, err := sumOf(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

// watchedCurl has the arguments of the real curl written in a file.
func watchedCurl(t *testing.T) (log string) {
	t.Helper()
	program, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("there is no curl here")
	}
	// Its own configuration must not be read.
	home := t.TempDir()
	write(t, filepath.Join(home, ".curlrc"), "header = \"Authorization: Bearer of-the-user\"\n")
	t.Setenv("HOME", home)
	t.Setenv("CURL_HOME", home)
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("no_proxy", "127.0.0.1")
	dir := fakeCommands(t, map[string]string{"curl": "echo \"$*\" >>\"$FAKE/log\"\nexec " + program + " \"$@\"\n"})
	return filepath.Join(dir, "log")
}

func TestDownloadFromARegistry(t *testing.T) {
	log := watchedCurl(t)
	for _, content := range []string{"v1", ""} {
		registry := newOCIRegistry(t, content)
		path := filepath.Join(t.TempDir(), "tool")
		want := Download{}.Object(map[string]string{"path": path, "url": registry.address(), "sha256": sumText(t, content)})
		if err := (Download{}).Write("/", want); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != content {
			t.Errorf("got %q (%v), want %q", got, err, content)
		}
		if len(registry.leaked) > 0 {
			t.Errorf("the storage got %q", registry.leaked)
		}
		if got := strings.Join(registry.scopes, "|"); got != "the registry repository:owner/name:pull" {
			t.Errorf("got a token for %q", got)
		}
	}
	arguments, err := os.ReadFile(log)
	if err != nil || strings.Contains(string(arguments), "token") || strings.Contains(string(arguments), "signature") {
		t.Errorf("got the arguments %q (%v), want no secret", arguments, err)
	}
}

func TestDownloadRefusedFromARegistry(t *testing.T) {
	watchedCurl(t)
	for name, tt := range map[string]struct {
		change func(*ociRegistry)
		sum    string
		want   string
	}{
		"another file":         {func(*ociRegistry) {}, strings.Repeat("0", 64), "has no file whose SHA-256 is 000"},
		"altered file":         {func(r *ociRegistry) { r.storage.Config.Handler = http.HandlerFunc(alter) }, "", "not the declared one"},
		"token not over https": {func(r *ociRegistry) { r.realm = "http://192.0.2.1/token" }, "", "192.0.2.1, which is not reached over https"},
		"file not over https":  {func(r *ociRegistry) { r.moved = "http://192.0.2.1/file?signature=abc" }, "", "192.0.2.1, which is not reached over https"},
		"password in a realm":  {func(r *ociRegistry) { r.realm = "http://a:b@127.0.0.1/" }, "", "cannot be used"},
		"another token":        {func(r *ociRegistry) { r.answer = `{"access_token":"other"}` }, "", "refuses an anonymous access (401)"},
		"no token":             {func(r *ociRegistry) { r.answer = `{}` }, "", "no token that can be used"},
		"strange token":        {func(r *ociRegistry) { r.answer = `{"token":"a\"\nurl = b"}` }, "", "no token that can be used"},
		"without end":          {func(r *ociRegistry) { r.moved = r.registry.URL + "/v2/owner/name/blobs/sha256:" + sumOfV1 }, "", "too many addresses"},
	} {
		t.Run(name, func(t *testing.T) {
			registry := newOCIRegistry(t, "v1")
			tt.change(registry)
			path := filepath.Join(t.TempDir(), "tool")
			sum := tt.sum
			if sum == "" {
				sum = sumText(t, "v1")
			}
			err := (Download{}).Write("/", Download{}.Object(map[string]string{"path": path, "url": registry.address(), "sha256": sum}))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
			if strings.Contains(err.Error(), ociToken) || strings.Contains(err.Error(), "signature") {
				t.Errorf("got a secret in %q", err)
			}
			if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 0 {
				t.Errorf("got %v (%v), want no file", entries, err)
			}
			if len(registry.leaked) > 0 {
				t.Errorf("the storage got %q", registry.leaked)
			}
		})
	}
}

const sumOfV1 = "3bfc269594ef649228e9a74bab00f042efc91d5acc6fbee31a382e80d42388fe"

func alter(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, "altered") }

func TestDownloadFromARegistryNeedsCurl(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	want := Download{}.Object(map[string]string{"path": filepath.Join(t.TempDir(), "a"), "url": "oci://127.0.0.1:1/a", "sha256": sumOfV1})
	if err := (Download{}).Write("/", want); err == nil || !strings.Contains(err.Error(), "has no curl") {
		t.Errorf("got %v, want curl to be asked for", err)
	}
}

func TestAddressesOfARegistry(t *testing.T) {
	check := Download{}.Arguments()["url"].Check
	for value, valid := range map[string]bool{
		"oci://ghcr.io/owner/name": true, "oci://localhost:5000/a": true, "oci://[::1]:5000/a/b__c": true,
		"oci://ghcr.io": false, "oci://ghcr.io/": false, "oci://ghcr.io/a:v1": false, "oci://ghcr.io/a@sha256:" + sumOfV1: false,
		"oci://user:password@ghcr.io/a": false, "oci://ghcr.io/A": false, "oci://ghcr.io/a/../b": false, "oci://ghcr.io/a?b": false, "oci://-a/b": false,
	} {
		if got := check(value) == ""; got != valid {
			t.Errorf("%s: got valid %t, want %t", value, got, valid)
		}
	}
	// Only a registry of this machine leads to an address without encryption.
	for registry, want := range map[string]map[string]bool{
		"ghcr.io":        {"https://a/b": true, "http://a/b": false, "http://127.0.0.1/b": false, "file:///a": false},
		"127.0.0.1:5000": {"https://a/b": true, "http://a/b": false, "http://localhost:1/b": true},
	} {
		for address, valid := range want {
			if to, err := (blob{registry: registry}).follow(address); (err == nil) != valid {
				t.Errorf("%s leads to %s: got %v (%v), want valid %t", registry, address, to, err, valid)
			}
		}
	}
	if got := quoted(`a"b\c` + "\n"); got != `"a\"b\\c\n"` {
		t.Errorf("got %s", got)
	}
}

func TestChallenge(t *testing.T) {
	for headers, want := range map[string]string{
		"HTTP/1.1 200 Connection established\r\nWWW-Authenticate: Bearer a\r\n\r\nHTTP/2 401\r\nwww-authenticate: Bearer realm=\"b\"\r\n\r\n": `Bearer realm="b"`,
		"HTTP/2 401\r\nWWW-Authenticate: Basic realm=\"a\"\r\nWWW-Authenticate: Bearer realm=\"b\"\r\n":                                       `Bearer realm="b"`,
		"HTTP/2 503\r\nWWW-Authenticate: Bearer a\r\n\r\nHTTP/2 401\r\n\r\n":                                                                  "",
	} {
		if got := challengeIn(headers); got != want {
			t.Errorf("%q: got %q, want %q", headers, got, want)
		}
	}
	if _, err := (blob{registry: "a", name: "b"}).token(`Basic realm="a"`); err == nil || !strings.Contains(err.Error(), "asks for a password") {
		t.Errorf("got %v, want a password to be refused", err)
	}
}
