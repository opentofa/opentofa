// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"slices"
	"strings"
	"testing"
)

func TestEraser(t *testing.T) {
	eraser, err := NewEraser([]string{`\s+# count [0-9]+`, `(?s)<.*?>`})
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{"size 5 # count 12;": "size 5;", "a<\n>b<>c": "abc", "\xff # count 1\x00": "\xff\x00", "$1": "$1"} {
		if got := eraser.Erase(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
	if got := Eraser(nil).Erase("a"); got != "a" {
		t.Errorf("got %q without any expression", got)
	}
	for expression, want := range map[string]string{"[0-9": "missing closing ]", "a*": "matches the empty text", "(?=a)": "invalid"} {
		if _, err := NewEraser([]string{"a", expression}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", expression, err, want)
		}
	}
}

func matching(t *testing.T, kind Type, expressions map[string][]string) *Matches {
	t.Helper()
	matches, err := Match(kind, expressions)
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestMatches(t *testing.T) {
	file := func(content, mode string) *Object {
		return &Object{Attributes: map[string]string{"path": "/a", "mode": mode}, Content: []byte(content)}
	}
	value := func(live, atBoot string) *Object {
		return &Object{Attributes: map[string]string{"name": "a.b", "value": live, "at_boot": atBoot}}
	}
	content := matching(t, File{}, map[string][]string{"content": {"#[0-9]+"}})
	parameter := matching(t, Sysctl{}, map[string][]string{"value": {"#[0-9]+"}})
	tests := []struct {
		name                 string
		matches              *Matches
		desired, found, want *Object
		names                []string
		same                 bool
	}{
		{"nothing is ignored", nil, file("a#1", "0644"), file("a#2", "0644"), file("a#1", "0644"), nil, false},
		{"a part", content, file("a#1", "0644"), file("a#2", "0644"), file("a#2", "0644"), []string{"content"}, true},
		{"a part and another argument", content, file("a#1", "0600"), file("a#2", "0644"), file("a#2", "0600"), []string{"content"}, false},
		{"another part", content, file("b#1", "0644"), file("a#2", "0644"), file("b#1", "0644"), nil, false},
		{"the same text", content, file("a#1", "0644"), file("a#1", "0644"), file("a#1", "0644"), nil, true},
		{"an absent object", content, file("a#1", "0644"), nil, file("a#1", "0644"), nil, false},
		{"an unknown object", content, nil, file("a#1", "0644"), nil, nil, false},
		{"an argument of two attributes", parameter, value("1#1", "1#1"), value("1#2", "1#3"), value("1#2", "1#3"), []string{"value"}, true},
		{"one of the two", parameter, value("1#1", "1#1"), value("1#2", "2#3"), value("1#1", "1#1"), nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, names := tt.matches.Keep(tt.desired, tt.found)
			if !got.Equal(tt.want) || !slices.Equal(names, tt.names) {
				t.Errorf("got %+v and %q, want %+v and %q", got, names, tt.want, tt.names)
			}
			if same := tt.matches.Erase(tt.desired).Equal(tt.matches.Erase(tt.found)); same != tt.same {
				t.Errorf("same: got %v, want %v", same, tt.same)
			}
		})
	}
	if !content.SameContent([]byte("a#1"), []byte("a")) || content.SameContent([]byte("a"), []byte("b")) || (*Matches)(nil).SameContent([]byte("a"), []byte("b")) {
		t.Error("the contents are not compared as expected")
	}
	if !parameter.SameAttribute("at_boot", "1#1", "1") || parameter.SameAttribute("name", "1#1", "1") || (*Matches)(nil).SameAttribute("a", "a", "b") {
		t.Error("the attributes are not compared as expected")
	}
	if got := content.OfContent(); !slices.Equal(got, []string{"#[0-9]+"}) || parameter.OfContent() != nil || (*Matches)(nil).OfContent() != nil {
		t.Errorf("got %q for the content", got)
	}
}

func TestTextsAreCompared(t *testing.T) {
	for typeName, kind := range types {
		for name, argument := range kind.Arguments() {
			if argument.Text && (argument.Option || argument.List || Identifies(kind, name)) {
				t.Errorf("%s: no part of %s can be ignored", typeName, name)
			}
			if argument.Content && !argument.Text {
				t.Errorf("%s: %s is a text", typeName, name)
			}
		}
	}
}

func TestNftablesErasing(t *testing.T) {
	// Each list shows another number.
	dir, _ := FakeNftables(t, map[string]string{
		"nft": `case "$*" in
"--stateless list table inet demo") echo "table inet demo {"; echo "SIZE 9 # count $(wc -l <"$FAKE/lists")"; cat "$FAKE/more"; echo "}"; echo >>"$FAKE/lists" ;;
esac
`,
		"systemctl": "",
	})
	write(t, dir+"/lists", "")
	write(t, dir+"/more", "")
	want := Nftables{}.Object(map[string]string{"table": "inet demo", "rules": "size 9"})
	if err := (Nftables{}).Write("/", want); err != nil {
		t.Fatal(err)
	}
	eraser, err := NewEraser([]string{" # count [0-9]+"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := (Nftables{}).ReadErasing("/", "inet demo", eraser.Erase); err != nil || !got.Equal(want) {
		t.Errorf("got %+v (%v), want what was written", got, err)
	}
	if got, err := (Nftables{}).Read("/", "inet demo"); err != nil || !strings.Contains(string(got.Content), "# count") {
		t.Errorf("got %+v (%v), want what is loaded", got, err)
	}
	write(t, dir+"/more", "chain other\n")
	if got, err := (Nftables{}).ReadErasing("/", "inet demo", eraser.Erase); err != nil || !strings.Contains(string(got.Content), "chain other") {
		t.Errorf("got %+v (%v), want what is loaded", got, err)
	}
}
