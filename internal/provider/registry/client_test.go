// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestClientRefuses(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) }))
	defer plain.Close()
	answers := map[string]http.HandlerFunc{
		"redirect to http": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, plain.URL, http.StatusFound) },
		"http as service": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"providers.v1": "` + plain.URL + `/"}`))
		},
		"no service":     func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"modules.v1": "/"}`)) },
		"not found":      http.NotFound,
		"failure":        func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		"not a document": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) },
		"nothing comes":  func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		"half an answer": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("{"))
		},
	}
	tests := []struct{ name, want string }{
		{"redirect to http", "only https is allowed"},
		{"http as service", "only https is allowed"},
		{"no service", "has no providers"},
		{"not found", "is not a registry"},
		{"failure", "the server answered 502"},
		{"not a document", "invalid character"},
		{"nothing comes", "nothing came for 200ms"},
		{"half an answer", "unexpected EOF"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewTLSServer(answers[tt.name])
			defer server.Close()
			client := NewClient(server.Client().Transport, nil)
			// The others would fail on a busy computer.
			if tt.name == "nothing comes" {
				client.idle = 200 * time.Millisecond
			}
			_, err := client.Versions(t.Context(), Address{Host: server.Listener.Addr().String(), Namespace: "org", Type: "test"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want an error with %q", err, tt.want)
			}
		})
	}
}

// TestClientChecksCertificates reaches a server whose certificate nobody knows.
func TestClientChecksCertificates(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	_, err := NewClient(nil, nil).Versions(t.Context(), Address{Host: server.Listener.Addr().String(), Namespace: "org", Type: "test"})
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("got %v, want an error about the certificate", err)
	}
}

func TestLimitOfAnAnswer(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, 2<<20)) }))
	defer server.Close()
	client := NewClient(server.Client().Transport, nil)
	request, err := http.NewRequest(http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(t.TempDir() + "/file")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if _, err := client.get(t.Context(), request.URL, file, 1<<20, time.Minute); err == nil || !strings.Contains(err.Error(), "more than 1 MiB") {
		t.Errorf("got %v, want an error about the size", err)
	}
	if info, err := file.Stat(); err != nil || info.Size() > 1<<20+1 {
		t.Errorf("got %v and %v, want no more than the limit", info.Size(), err)
	}
}
