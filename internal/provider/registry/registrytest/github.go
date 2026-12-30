// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registrytest

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// assets is the host that GitHub sends to for the files of the releases.
const assets = "release-assets.githubusercontent.com"

// GitHub returns what reaches the server in place of the hosts of GitHub. Any other
// host is refused.
func (s *Server) GitHub() http.RoundTripper { return github{s} }

type github struct{ server *Server }

func (g github) RoundTrip(request *http.Request) (*http.Response, error) {
	switch request.URL.Host {
	case "api.github.com", "github.com", assets:
	default:
		return nil, fmt.Errorf("a request goes to %s", request.URL.Host)
	}
	sent := request.Clone(request.Context())
	sent.URL.Host = g.server.Host()
	response, err := g.server.Transport().RoundTrip(sent)
	if err == nil {
		response.Request = request
	}
	return response, err
}

// GotCredentials tells whether a request had some.
func (s *Server) GotCredentials() bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.credentials
}

// Files returns the files of a release of GitHub, by name: the archives, their sums and
// the signature. The name of the release is the one of the provider.
func (s *Server) Files(r Release) map[string][]byte {
	s.t.Helper()
	files := map[string][]byte{}
	start := cmp.Or(r.Start, "terraform-provider-"+r.Name) + "_"
	var sums strings.Builder
	for _, platform := range r.Platforms {
		archive := Archive(s.t, map[string]string{start + "v" + r.Version: string(r.Program), "README.md": "For " + platform + "\n"})
		name := start + r.Version + "_" + platform + ".zip"
		files[name] = archive
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(archive), name)
	}
	name := start + r.Version + "_SHA256SUMS"
	files[name] = []byte(sums.String())
	if r.Key != nil {
		files[name+".sig"] = r.Key.Sign(files[name], time.Second)
	}
	return files
}

// Attach publishes a release of a repository of GitHub, such as org/repository, with
// files. It comes before the former ones, as GitHub gives them.
func (s *Server) Attach(repository, tag string, files map[string][]byte) {
	s.t.Helper()
	list := []map[string]string{}
	for name, content := range files {
		list = append(list, map[string]string{"name": name})
		path := "/" + repository + "/releases/download/" + tag + "/" + name
		s.Handle(path, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://"+assets+"/files"+path+"?sig=temporary", http.StatusFound)
		})
		s.Bytes("/files"+path, content)
	}
	s.list[repository] = append([]any{map[string]any{"tag_name": tag, "assets": list}}, s.list[repository]...)
	s.JSON("/repos/"+repository+"/releases", s.list[repository])
}
