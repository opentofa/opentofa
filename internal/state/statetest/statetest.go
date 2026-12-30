// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package statetest is a server that speaks enough of S3 for the tests of the
// states kept in a bucket.
package statetest

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/opentofa/opentofa/internal/state"
)

// Name is the name of the only bucket of the server.
const Name = "states"

// Server is a server with one bucket, in memory.
type Server struct {
	URL string

	mutex   sync.Mutex
	objects map[string][]byte
	answer  func(r *http.Request, name string) Answer
}

// Answer tells how the server answers a request.
type Answer int

// The ways to answer.
const (
	// Normal does what is asked.
	Normal Answer = iota
	// Unconditional does it without looking at the conditions.
	Unconditional
	// Unsupported refuses it when it has a condition.
	Unsupported
	// Lost does it and closes the connection without an answer.
	Lost
	// Down closes the connection.
	Down
	// Denied refuses it for good.
	Denied
	// Changed refuses it when it has a condition, as if another command had just changed
	// the object.
	Changed
)

// New starts a server, which stops with the test, and gives credentials for it
// to the environment, where nothing of the user is left.
func New(t *testing.T) *Server {
	t.Helper()
	nowhere := filepath.Join(t.TempDir(), "none")
	for name, value := range map[string]string{
		"AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "not-a-secret", "AWS_SESSION_TOKEN": "", "AWS_PROFILE": "",
		"AWS_CONFIG_FILE": nowhere, "AWS_SHARED_CREDENTIALS_FILE": nowhere, "AWS_EC2_METADATA_DISABLED": "true",
	} {
		t.Setenv(name, value)
	}
	s := &Server{objects: map[string][]byte{}}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	s.URL = server.URL
	return s
}

// Bucket returns the place of a state on the server.
func (s *Server) Bucket(path string) state.Bucket {
	return state.Bucket{Bucket: Name, Path: path, Region: "test", Endpoint: s.URL}
}

// Answers chooses how to answer the next requests, given the name of their
// object. Without a function, all the answers are normal.
func (s *Server) Answers(answer func(r *http.Request, name string) Answer) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.answer = answer
}

// Always gives the same answer to every request.
func (s *Server) Always(answer Answer) {
	s.Answers(func(*http.Request, string) Answer { return answer })
}

// Objects returns the content of the objects by name.
func (s *Server) Objects() map[string][]byte {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return maps.Clone(s.objects)
}

// Put replaces an object.
func (s *Server) Put(name string, content []byte) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.objects[name] = content
}

// Remove deletes an object, which may be absent.
func (s *Server) Remove(name string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	delete(s.objects, name)
}

func tag(content []byte) string {
	sum := md5.Sum(content)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	bucket, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	s.mutex.Lock()
	defer s.mutex.Unlock()
	answer := Normal
	if s.answer != nil {
		answer = s.answer(r, name)
	}
	switch {
	case err != nil || answer == Down:
		panic(http.ErrAbortHandler)
	case answer == Denied || !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test/"):
		refuse(w, http.StatusForbidden, "AccessDenied")
	case bucket != Name:
		refuse(w, http.StatusNotFound, "NoSuchBucket")
	case r.Method == http.MethodPut:
		s.put(w, r, name, body, answer)
	case r.Method == http.MethodDelete:
		delete(s.objects, name)
		w.WriteHeader(http.StatusNoContent)
	case name == "":
		s.list(w, r.URL.Query().Get("prefix"), r.URL.Query().Get("delimiter"))
	default:
		s.get(w, name)
	}
	if answer == Lost {
		panic(http.ErrAbortHandler)
	}
}

func refuse(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<Error><Code>%s</Code><Message>refused</Message></Error>", code)
}

func (s *Server) put(w http.ResponseWriter, r *http.Request, name string, body []byte, answer Answer) {
	current, exists := s.objects[name]
	absent, version := r.Header.Get("If-None-Match"), r.Header.Get("If-Match")
	switch {
	case answer == Unsupported && absent+version != "":
		refuse(w, http.StatusNotImplemented, "NotImplemented")
		return
	case answer == Changed && absent+version != "":
		refuse(w, http.StatusPreconditionFailed, "PreconditionFailed")
		return
	case answer == Unconditional:
	case version != "" && !exists:
		refuse(w, http.StatusNotFound, "NoSuchKey")
		return
	case absent == "*" && exists, version != "" && version != tag(current):
		refuse(w, http.StatusPreconditionFailed, "PreconditionFailed")
		return
	}
	s.objects[name] = body
	w.Header().Set("ETag", tag(body))
}

func (s *Server) get(w http.ResponseWriter, name string) {
	content, ok := s.objects[name]
	if !ok {
		refuse(w, http.StatusNotFound, "NoSuchKey")
		return
	}
	w.Header().Set("ETag", tag(content))
	_, _ = w.Write(content)
}

func (s *Server) list(w http.ResponseWriter, prefix, delimiter string) {
	type object struct{ Key string }
	type directory struct{ Prefix string }
	var result struct {
		XMLName        xml.Name `xml:"ListBucketResult"`
		Contents       []object
		CommonPrefixes []directory
	}
	for _, name := range slices.Sorted(maps.Keys(s.objects)) {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		if start, _, ok := strings.Cut(name[len(prefix):], delimiter); ok && delimiter != "" {
			if one := (directory{prefix + start + delimiter}); !slices.Contains(result.CommonPrefixes, one) {
				result.CommonPrefixes = append(result.CommonPrefixes, one)
			}
		} else {
			result.Contents = append(result.Contents, object{name})
		}
	}
	_ = xml.NewEncoder(w).Encode(result)
}
