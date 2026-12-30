// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"maps"
	"reflect"
	"slices"
	"testing"
)

// examples holds two values for each argument of each type. The arguments that are
// set instead of others have their own example.
var examples = []struct {
	kind   string
	values map[string][2]string
}{
	{"archive", map[string][2]string{"path": {"/a", "/b"}, "sha256": {"a", "b"}, "strip": {"1", "2"}, "source": {"/a.tar", "/b.tar"}}},
	{"authorized_key", map[string][2]string{"user": {"a", "b"}, "key": {"ssh-rsa AAAA a", "ssh-rsa BBBB b"}, "options": {"a", "b"}}},
	{"check", map[string][2]string{"command": {"a", "b"}, "timeout": {"1", "2"}}},
	{"command", map[string][2]string{"unless": {"a", "b"}, "create": {"a", "b"}, "delete": {"a", "b"}}},
	{"command", map[string][2]string{"creates": {"/a", "/b"}, "create": {"a", "b"}}},
	{"cron", map[string][2]string{"name": {"a", "b"}, "schedule": {"@daily", "@hourly"}, "user": {"a", "b"}, "command": {"a", "b"}}},
	{"directory", map[string][2]string{"path": {"/a", "/b"}, "mode": {"0700", "0755"}, "owner": {"a", "b"}, "group": {"a", "b"}}},
	{"disk", map[string][2]string{"device": {"/dev/disk/by-id/a", "/dev/disk/by-id/b"}, "erase": {"a", "b"}, "esp_size": {"1G", "2G"}, "root_size": {"8G", "9G"}}},
	{"download", map[string][2]string{"path": {"/a", "/b"}, "mode": {"0600", "0644"}, "owner": {"a", "b"}, "group": {"a", "b"}, "sha256": {"a", "b"}, "url": {"http://a", "http://b"}}},
	{"file", map[string][2]string{"path": {"/a", "/b"}, "mode": {"0600", "0644"}, "owner": {"a", "b"}, "group": {"a", "b"}, "content": {"a", "b"}, "validate": {"a %s", "b %s"}}},
	{"group", map[string][2]string{"name": {"a", "b"}, "gid": {"1", "2"}, "system": {"true", "false"}}},
	{"hostname", map[string][2]string{"name": {"a", "b"}}},
	{"mount", map[string][2]string{"path": {"/a", "/b"}, "source": {"a", "b"}, "type": {"a", "b"}, "options": {"a", "b"}}},
	{"nftables", map[string][2]string{"table": {"ip a", "ip b"}, "rules": {"a", "b"}}},
	{"package", map[string][2]string{"name": {"a", "b"}, "version": {"1", "2"}, purgeOnDelete: {"true", "false"}}},
	{"package_repository", map[string][2]string{"name": {"a", "b"}, "url": {"http://a", "http://b"}, "key": {"a", "b"}, "suites": {"a", "b"}, "components": {"a", "b"}}},
	{"service", map[string][2]string{"name": {"a", "b"}, "running": {"true", "false"}, "enabled": {"true", "false"}, stopOnDelete: {"true", "false"}}},
	{"symlink", map[string][2]string{"path": {"/a", "/b"}, "target": {"a", "b"}}},
	{"sysctl", map[string][2]string{"name": {"a.a", "b.b"}, "value": {"1", "2"}}},
	{"system", map[string][2]string{"disk": {"/dev/disk/by-id/a", "/dev/disk/by-id/b"}, "hostname": {"a", "b"}, "authorized_keys": {"ssh-ed25519 AAAA a", "ssh-ed25519 BBBB b"}, "mirror": {"http://a", "http://b"}, "security_mirror": {"http://a", "http://b"}, "restart_timeout": {"60", "120"}}},
	{"user", map[string][2]string{"name": {"a", "b"}, "uid": {"1", "2"}, "group": {"a", "b"}, "groups": {"a", "b"}, "home": {"/a", "/b"},
		"shell": {"/a", "/b"}, "comment": {"a", "b"}, "create_home": {"true", "false"}, "system": {"true", "false"}}},
}

func TestArgumentsTellWhatTheyGive(t *testing.T) {
	seen := map[string]bool{}
	for _, example := range examples {
		kind := types[example.kind]
		first := map[string]string{}
		for name, two := range example.values {
			first[name] = two[0]
		}
		before := kind.Object(first)
		for name, two := range example.values {
			seen[example.kind+"."+name] = true
			second := maps.Clone(first)
			second[name] = two[1]
			after, declared := kind.Object(second), kind.Arguments()[name]
			var attributes []string
			for _, attribute := range slices.Sorted(maps.Keys(before.Attributes)) {
				if before.Attributes[attribute] != after.Attributes[attribute] {
					attributes = append(attributes, attribute)
				}
			}
			if want := slices.Sorted(slices.Values(declared.attributes(name))); !slices.Equal(attributes, want) {
				t.Errorf("%s: %s gives the attributes %q and tells %q", example.kind, name, attributes, want)
			}
			if changed := string(before.Content) != string(after.Content); changed != declared.Content {
				t.Errorf("%s: %s gives the content: %v, and tells %v", example.kind, name, changed, declared.Content)
			}
			if changed := before.Options[name] != after.Options[name]; changed != declared.Option {
				t.Errorf("%s: %s gives an option: %v, and tells %v", example.kind, name, changed, declared.Option)
			}
		}
	}
	for typeName, kind := range types {
		for name := range kind.Arguments() {
			if !seen[typeName+"."+name] {
				t.Errorf("%s: no example for %s", typeName, name)
			}
		}
	}
}

func TestIdentifies(t *testing.T) {
	for typeName, want := range map[string][]string{
		"authorized_key": {"key", "user"}, "check": {"command"}, "command": {"creates", "unless"}, "file": {"path"}, "hostname": nil, "nftables": {"table"}, "sysctl": {"name"},
	} {
		var got []string
		for _, name := range slices.Sorted(maps.Keys(types[typeName].Arguments())) {
			if Identifies(types[typeName], name) {
				got = append(got, name)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", typeName, got, want)
		}
	}
}

func TestKeptObject(t *testing.T) {
	object := func(content string, options map[string]string, attributes ...string) *Object {
		o := &Object{Attributes: map[string]string{}, Options: options}
		if content != "" {
			o.Content = []byte(content)
		}
		for i := 0; i < len(attributes); i += 2 {
			o.Attributes[attributes[i]] = attributes[i+1]
		}
		return o
	}
	none := map[string]string{}
	tests := []struct {
		name, kind string
		kept       []string
		declared   map[string]string
		found      *Object
		last       map[string]string
		want       *Object
	}{
		{"content", "file", []string{"content"}, map[string]string{"path": "/a", "content": "new", "mode": "0600"},
			object("old", nil, "path", "/a", "mode", "0644", "owner", "web"), nil,
			object("old", none, "path", "/a", "mode", "0600")},
		{"a value by default", "file", []string{"mode"}, map[string]string{"path": "/a", "content": "new"},
			object("old", nil, "path", "/a", "mode", "0640"), nil,
			object("new", none, "path", "/a", "mode", "0640")},
		{"what can be left out", "file", []string{"group", "owner"}, map[string]string{"path": "/a", "content": "new", "owner": "root"},
			object("old", nil, "path", "/a", "mode", "0644", "owner", "web", "group", "web"), nil,
			object("new", none, "path", "/a", "mode", "0644")},
		{"two attributes", "sysctl", []string{"value"}, map[string]string{"name": "a.b", "value": "1"},
			object("", nil, "name", "a.b", "value", "2", "at_boot", "3"), nil,
			object("", nil, "name", "a.b", "value", "2", "at_boot", "3")},
		{"a value that is not known", "mount", []string{"source"}, map[string]string{"path": "/a", "type": "ext4"},
			object("", nil, "path", "/a", "source", "disk", "type", "xfs", "options", "ro", "mounted", "true"), nil,
			object("", nil, "path", "/a", "source", "disk", "type", "ext4", "options", "defaults", "mounted", "true")},
		{"the last option", "download", []string{"url"}, map[string]string{"path": "/a", "sha256": "b", "url": "http://new"},
			object("", nil, "path", "/a", "mode", "0644", "sha256", "a"), map[string]string{"url": "http://old"},
			object("", map[string]string{"url": "http://old"}, "path", "/a", "mode", "0644", "sha256", "b")},
		{"an option of an object that was not managed", "download", []string{"url"}, map[string]string{"path": "/a", "sha256": "b", "url": "http://new"},
			object("", nil, "path", "/a", "mode", "0644", "sha256", "a"), nil,
			object("", map[string]string{"url": "http://new"}, "path", "/a", "mode", "0644", "sha256", "b")},
		{"a new option", "file", []string{"validate"}, map[string]string{"path": "/a", "content": "a", "validate": "true %s"},
			object("a", nil, "path", "/a", "mode", "0644"), none,
			object("a", none, "path", "/a", "mode", "0644")},
		{"an option by default", "check", []string{"timeout"}, map[string]string{"command": "true", "timeout": "5"},
			object("", nil, "command", "true"), none,
			object("", map[string]string{"timeout": "60"}, "command", "true")},
		{"an option that the state misses", "command", []string{"create", "delete"}, map[string]string{"unless": "true", "create": "a", "delete": "b"},
			object("", nil, "unless", "true"), none,
			object("", map[string]string{"create": "a"}, "unless", "true")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			declared := maps.Clone(tt.declared)
			if got := Keep(types[tt.kind], tt.kept).Object(tt.declared, tt.found, tt.last); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if !maps.Equal(declared, tt.declared) {
				t.Errorf("the arguments changed: %v", tt.declared)
			}
		})
	}
}

func TestKeptComparison(t *testing.T) {
	file := func(content, mode string) *Object {
		return &Object{Attributes: map[string]string{"path": "/a", "mode": mode}, Content: []byte(content)}
	}
	nginx := func(version, files string, brought map[string]string) *Object {
		return &Object{Attributes: map[string]string{"name": "nginx", "version": version}, Content: []byte(files), Brought: brought}
	}
	content, version := Keep(File{}, []string{"content"}), Keep(Package{}, []string{"version"})
	tests := []struct {
		name string
		kept *Kept
		a, b *Object
		want bool
	}{
		{"nothing is kept", nil, file("a", "0644"), file("b", "0644"), false},
		{"the content", content, file("a", "0644"), file("b", "0644"), true},
		{"the rest", content, file("a", "0644"), file("a", "0600"), false},
		{"a removal", content, file("a", "0644"), nil, false},
		{"the versions", version, nginx("1", "a", map[string]string{"common": "1"}), nginx("2", "b", map[string]string{"common": "2"}), true},
		{"what came with it goes", version, nginx("1", "a", map[string]string{"common": "1"}), nginx("2", "b", map[string]string{}), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.kept.Without(tt.a).Equal(tt.kept.Without(tt.b)); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
	before := nginx("1", "a", map[string]string{"common": "1"})
	if version.Without(before); before.Brought["common"] != "1" || before.Attributes["version"] != "1" {
		t.Errorf("the object changed: %+v", before)
	}
}

func TestKeptNeeds(t *testing.T) {
	kept := Keep(File{}, []string{"content", "validate"})
	for _, tt := range []struct {
		name string
		last map[string]string
		want bool
	}{{"path", map[string]string{}, true}, {"content", nil, false}, {"validate", nil, true}, {"validate", map[string]string{}, false}} {
		if got := kept.Needs(tt.name, tt.last); got != tt.want {
			t.Errorf("%s with %v: got %v, want %v", tt.name, tt.last, got, tt.want)
		}
	}
}
