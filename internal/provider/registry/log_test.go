// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/logging"
)

// TestLogOfADownload looks for the temporary access of an address in the logs.
func TestLogOfADownload(t *testing.T) {
	for name, value := range map[string]string{logging.LevelVariable: "trace", logging.FileVariable: "", logging.FormatVariable: ""} {
		t.Setenv(name, value)
	}
	var logs bytes.Buffer
	_, stop, err := logging.Start(&logs)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/first" {
			http.Redirect(w, r, "/second?signature=secret", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("text"))
	}))
	defer server.Close()
	from, err := url.Parse(strings.Replace(server.URL, "://", "://user:secret@", 1) + "/first?token=secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewClient(server.Client().Transport, nil).get(t.Context(), from, io.Discard, 100, time.Minute); err != nil {
		t.Fatal(err)
	}
	stop()
	got := logs.String()
	for _, want := range []string{"/first to=" + server.URL + "/second\n", "/first status=200 bytes=4 seconds="} {
		if !strings.Contains(got, want) {
			t.Errorf("got %q, want %q in it", got, want)
		}
	}
	if strings.Contains(got, "secret") {
		t.Errorf("got a secret in %q", got)
	}
}
