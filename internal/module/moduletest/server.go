// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package moduletest

import (
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Server gives Git repositories over HTTPS. The names of those of github.com lead
// to it, and git has no other configuration.
type Server struct {
	t      *testing.T
	root   string
	server *httptest.Server
	mutex  sync.Mutex
	asked  []string
	pages  map[string]http.HandlerFunc
}

// NewServer returns a server without any repository, which the git of the test
// reaches.
func NewServer(t *testing.T) *Server {
	t.Helper()
	path, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatalf("the tests of the remote modules need git: %v", err)
	}
	s := &Server{t: t, root: t.TempDir(), pages: map[string]http.HandlerFunc{}}
	backend := &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(path)), "git-http-backend"), Env: []string{
		"GIT_PROJECT_ROOT=" + s.root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + s.root,
	}}
	s.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mutex.Lock()
		s.asked = append(s.asked, r.URL.Path)
		page := s.pages[r.URL.Path]
		s.mutex.Unlock()
		if page != nil {
			page(w, r)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(s.server.Close)

	home := t.TempDir()
	certificate, configuration := filepath.Join(home, "certificate.pem"), filepath.Join(home, "gitconfig")
	s.write(certificate, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.server.Certificate().Raw})))
	s.write(configuration, fmt.Sprintf("[http]\n\tsslCAInfo = %s\n[url %q]\n\tinsteadOf = https://github.com/\n", certificate, s.server.URL+"/"))
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", configuration)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return s
}

func (s *Server) write(path, text string) {
	s.t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

// URL returns the address of the server.
func (s *Server) URL() string { return s.server.URL }

// Asked returns the paths that were asked for, and forgets them.
func (s *Server) Asked() []string {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	asked := s.asked
	s.asked = nil
	return asked
}

// Handle answers a path with a function, or as before when it is nil.
func (s *Server) Handle(path string, page http.HandlerFunc) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.pages[path] = page
}

// Repository is a repository of the server.
type Repository struct {
	t *testing.T
	// Dir is where it is.
	Dir string
}

// Repository makes a repository, such as org/modules, whose objects have names in
// SHA-1, or in the format that is given.
func (s *Server) Repository(name string, format ...string) *Repository {
	s.t.Helper()
	r := &Repository{s.t, filepath.Join(s.root, name)}
	r.git("", append([]string{"init", "--quiet", "--bare", "--template="}, append(format, r.Dir)...)...)
	return r
}

func (r *Repository) git(input string, arguments ...string) string {
	r.t.Helper()
	command := exec.Command("git", arguments...)
	command.Stdin = strings.NewReader(input)
	output, err := command.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", arguments, err, output)
	}
	return strings.TrimSpace(string(output))
}

// Object adds an object and returns its name.
func (r *Repository) Object(kind, body string) string {
	r.t.Helper()
	return r.git(body, "--git-dir="+r.Dir, "hash-object", "-w", "--stdin", "--literally", "-t", kind)
}

// Ref gives a name to an object.
func (r *Repository) Ref(name, id string) {
	r.t.Helper()
	r.git("", "--git-dir="+r.Dir, "update-ref", name, id)
}

// Tree adds the files of a directory, by path, and returns its name. The content
// of a link is "-> " and where it leads.
func (r *Repository) Tree(files map[string]string) string {
	r.t.Helper()
	// Git sorts a directory as if a slash ended its name.
	entries, below := map[string]string{}, map[string]map[string]string{}
	for path, content := range files {
		if name, rest, ok := strings.Cut(path, "/"); ok {
			if below[name] == nil {
				below[name] = map[string]string{}
			}
			below[name][rest] = content
			continue
		}
		mode := "100644 "
		if target, ok := strings.CutPrefix(content, "-> "); ok {
			mode, content = "120000 ", target
		}
		entries[path] = mode + path + "\x00" + r.raw(r.Object("blob", content))
	}
	for name, inside := range below {
		entries[name+"/"] = "40000 " + name + "\x00" + r.raw(r.Tree(inside))
	}
	var body strings.Builder
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		body.WriteString(entries[name])
	}
	return r.Object("tree", body.String())
}

func (r *Repository) raw(id string) string {
	raw, err := hex.DecodeString(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(raw)
}

const person = "Somebody <somebody@example.org> 1700000000 +0000\n"

// Commit adds a commit with these files, signed unless the key is nil.
func (r *Repository) Commit(files map[string]string, key Signer) string {
	r.t.Helper()
	return r.CommitOf(r.Tree(files), key)
}

// CommitOf adds a commit with a tree that is already there.
func (r *Repository) CommitOf(tree string, key Signer) string {
	r.t.Helper()
	header, message := "tree "+tree+"\nauthor "+person+"committer "+person, "\nA commit\n"
	if key == nil {
		return r.Object("commit", header+message)
	}
	field := "gpgsig "
	if len(tree) == 64 {
		field = "gpgsig-sha256 "
	}
	signature := strings.TrimSuffix(key.Sign([]byte(header+message)), "\n")
	return r.Object("commit", header+field+strings.ReplaceAll(signature, "\n", "\n ")+"\n"+message)
}

// Tag adds an annotated tag, signed unless the key is nil.
func (r *Repository) Tag(name, commit string, key Signer) {
	r.t.Helper()
	body := "object " + commit + "\ntype commit\ntag " + name + "\ntagger " + person + "\n" + name + "\n"
	if key != nil {
		body += key.Sign([]byte(body))
	}
	r.Ref("refs/tags/"+name, r.Object("tag", body))
}
