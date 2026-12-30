// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package module

import (
	"strings"
	"testing"
)

func TestParseSource(t *testing.T) {
	const id = "0123456789012345678901234567890123456789"
	tests := []struct{ text, version, repository, url, dir, key string }{
		{"github.com/Org/Modules//nginx", "~> 1.2", "github.com/org/modules", "https://github.com/Org/Modules", "nginx", "github.com/org/modules ~> 1.2"},
		{"github.com/org/modules.git", "1.2.3", "github.com/org/modules", "https://github.com/org/modules.git", "", "github.com/org/modules 1.2.3"},
		{"github.com/org/modules//a/b/?ref=v1.2.3", "", "github.com/org/modules", "https://github.com/org/modules", "a/b", "github.com/org/modules?ref=v1.2.3"},
		{"https://Git.example.org:8443/Team/x.git//a?ref=" + id, "", "git.example.org:8443/Team/x", "https://git.example.org:8443/Team/x.git", "a", "git.example.org:8443/Team/x?ref=" + id},
		{"ssh://git@github.com/org/modules.git//nginx", ">= 1.0", "github.com/org/modules", "ssh://git@github.com/org/modules.git", "nginx", "github.com/org/modules >= 1.0"},
		{"ssh://git.example.org/~me/x", "1.0.0", "git.example.org/~me/x", "ssh://git.example.org/~me/x", "", "git.example.org/~me/x 1.0.0"},
		{"https://git.example.org/x?ref=nginx/v1.0.0", "", "git.example.org/x", "https://git.example.org/x", "", "git.example.org/x?ref=nginx/v1.0.0"},
	}
	for _, tt := range tests {
		source, err := ParseSource(tt.text, tt.version)
		if err != nil {
			t.Errorf("%s: %v", tt.text, err)
			continue
		}
		if source.Repository != tt.repository || source.URL != tt.url || source.Dir != tt.dir || source.Key() != tt.key {
			t.Errorf("%s: got %+v and %q", tt.text, source, source.Key())
		}
	}
}

func TestParseSourceRefuses(t *testing.T) {
	const version = "1.0.0"
	tests := []struct{ text, version, want string }{
		// Registries, and what looks like one.
		{"org/nginx/aws", version, "no module in a registry"},
		{"registry.example.com/org/nginx/aws", version, "no module in a registry"},
		{"gitlab.com/org/modules", version, "no module in a registry"},
		{"nginx", version, "is the path of a directory"},
		{"", version, "is the path of a directory"},
		{"/etc/modules", version, "is the path of a directory"},
		// Other protocols, some of which run a program.
		{"ext::sh -c touch% x//y", version, "is the path of a directory"},
		{"ext::sh://x", version, "https:// or ssh://"},
		{"file:///srv/modules", version, "https:// or ssh://"},
		{"http://git.example.org/x", version, "https:// or ssh://"},
		{"git://git.example.org/x", version, "https:// or ssh://"},
		{"HTTPS://git.example.org/x", version, "https:// or ssh://"},
		{"git::https://git.example.org/x", version, "without git::"},
		{"git@github.com:org/modules.git", version, "ssh://USER@HOST/PATH"},
		// Options in place of names.
		{"ssh://-oProxyCommand=touch/x", version, "is such as"},
		{"ssh://-oProxyCommand=x@host/x", version, "no password"},
		{"https://git.example.org/--upload-pack=touch", version, "is such as"},
		{"https://git.example.org/x?ref=--upload-pack=touch", "", "is a tag"},
		{"https://git.example.org/x?ref=v1:refs/heads/main", "", "is a tag"},
		{"https://git.example.org/x?ref=+v1", "", "is a tag"},
		{"https://git.example.org/x?ref=a..b", "", "is a tag"},
		{"https://git.example.org/x?ref=a//b", "", "is a tag"},
		{"https://git.example.org/x?ref=a/.b", "", "is a tag"},
		{"https://git.example.org/x?ref=", "", "is a tag"},
		{"https://git.example.org/x?ref=" + strings.Repeat("a", 201), "", "is a tag"},
		// Paths that leave the repository or the cache.
		{"https://git.example.org/../x", version, "is such as"},
		{"https://git.example.org/a/%2e%2e/x", version, "is such as"},
		{"https://git.example.org/", version, "is such as"},
		{"https:///x", version, "is such as"},
		{"https://git.example.org/x//../y", version, "a directory of the repository"},
		{"https://git.example.org/x//a//b", version, "a directory of the repository"},
		{"https://git.example.org/x//", version, "a directory of the repository"},
		{"github.com/org", version, "github.com/ORG/REPO"},
		{"github.com/org/modules/nginx", version, "github.com/ORG/REPO//DIR"},
		// Versions.
		{"github.com/org/modules", "", "needs a version"},
		{"github.com/org/modules", "new", `"new" is not a version`},
		{"github.com/org/modules?ref=v1.0.0", version, "not both"},
		{"github.com/org/modules?ref=v1.0.0&depth=1", "", "is ref="},
		{"github.com/org/modules?token=x", version, "is ref="},
	}
	for _, tt := range tests {
		if source, err := ParseSource(tt.text, tt.version); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %+v and %v, want an error with %q", tt.text, source, err, tt.want)
		}
	}
	for _, text := range []string{"https://me:hunter2@git.example.org/x", "https://hunter2@github.com/org/x", "ssh://me:hunter2@git.example.org/x", "me:hunter2@git.example.org/x", "https://me:hunter2/3@git.example.org/x", "git::https://hunter2@git.example.org/x"} {
		if source, err := ParseSource(text, version); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("got %+v and %v, want an error without the password", source, err)
		}
	}
}

func TestParseName(t *testing.T) {
	for text, want := range map[string]string{
		"github.com/Org": "github.com/org", "github.com/org/Modules.git": "github.com/org/modules", "Git.example.org:22/A/b": "git.example.org:22/A/b", "git.example.org/a/": "git.example.org/a",
	} {
		if got, err := ParseName(text); err != nil || got != want {
			t.Errorf("%s: got %q and %v, want %q", text, got, err, want)
		}
	}
	for _, text := range []string{"github.com", "github.com/", "https://github.com/org", "github.com/org/modules/nginx", "github.com/org//nginx", "", "*/x", "git.example.org/*"} {
		if got, err := ParseName(text); err == nil {
			t.Errorf("%s: got %q, want an error", text, got)
		}
	}
}
