// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package module

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// The kinds of the objects of Git.
const (
	kindTag    = "tag"
	kindCommit = "commit"
)

// commitID matches the whole name of a commit.
var commitID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// objectID returns the name of an object of Git, the hash of what it holds. Like
// another name, it is made with SHA-1, which most repositories have, or SHA-256.
func objectID(like, kind string, body []byte) string {
	sum := sha1.New()
	if len(like) == 2*sha256.Size {
		sum = sha256.New()
	}
	_, _ = fmt.Fprintf(sum, "%s %d\x00", kind, len(body))
	_, _ = sum.Write(body)
	return hex.EncodeToString(sum.Sum(nil))
}

// armors are the starts of the signatures that Git puts at the end of a tag.
var armors = []string{armorPGP, "-----BEGIN PGP MESSAGE-----", armorSSH, armorX509}

const (
	armorPGP  = "-----BEGIN PGP SIGNATURE-----"
	armorSSH  = "-----BEGIN SSH SIGNATURE-----"
	armorX509 = "-----BEGIN SIGNED MESSAGE-----"
)

// tagHeader is the start of a tag: what it names, and its own name.
var tagHeader = regexp.MustCompile(`^object ([0-9a-f]+)\ntype ([a-z]+)\ntag ([^\n]+)\n`)

// tag is an annotated tag.
type tag struct {
	// payload is what the signature is about, and all that is read.
	payload, signature []byte
	object, kind, name string
}

func parseTag(body []byte) (tag, error) {
	read := tag{payload: body}
	for at := 0; at < len(body); {
		line := body[at:]
		for _, armor := range armors {
			if bytes.HasPrefix(line, []byte(armor)) {
				read.payload, read.signature = body[:at], line
			}
		}
		end := bytes.IndexByte(line, '\n')
		if end < 0 {
			break
		}
		at += end + 1
	}
	header := tagHeader.FindSubmatch(read.payload)
	if header == nil {
		return tag{}, errors.New("this is not a tag of Git")
	}
	read.object, read.kind, read.name = string(header[1]), string(header[2]), string(header[3])
	return read, nil
}

// commit is a commit.
type commit struct {
	// payload is what the signature is about, and all that is read.
	payload, signature []byte
	tree               string
}

func parseCommit(id string, body []byte) (commit, error) {
	// A repository has a signature for each kind of hash. None of them covers the
	// others.
	field := "gpgsig"
	if len(id) == 2*sha256.Size {
		field = "gpgsig-sha256"
	}
	var read commit
	var signatures int
	header, message, _ := bytes.Cut(body, []byte("\n\n"))
	in := ""
	for line := range bytes.SplitSeq(header, []byte("\n")) {
		rest, continued := bytes.CutPrefix(line, []byte(" "))
		if !continued {
			name, value, _ := bytes.Cut(line, []byte(" "))
			in, rest = string(name), value
			if in == field {
				signatures++
			}
		}
		switch {
		case in == field:
			read.signature = append(append(read.signature, rest...), '\n')
		case !strings.HasPrefix(in, "gpgsig"):
			read.payload = append(append(read.payload, line...), '\n')
		}
	}
	read.payload = append(append(read.payload, '\n'), message...)
	tree, ok := bytes.CutPrefix(read.payload, []byte("tree "))
	if ok {
		tree, _, _ = bytes.Cut(tree, []byte("\n"))
	}
	if !commitID.Match(tree) || len(tree) != len(id) || signatures > 1 {
		return commit{}, errors.New("this is not a commit of Git")
	}
	read.tree = string(tree)
	return read, nil
}

// proof is what the objects of Git tell about a version: who signed what. The
// names of the objects are checked.
type proof struct {
	// tree is the one of the commit.
	tree string
	// what names what the signature is about. There is none when it is empty.
	what               string
	payload, signature []byte
}

// prove checks that a commit is the one of a ref, given what the two objects
// hold. The tag is nil when the ref is a commit or a lightweight tag.
func prove(ref, id string, commitBody, tagBody []byte) (*proof, error) {
	if objectID(id, kindCommit, commitBody) != id {
		return nil, errors.New("the content of the commit is not the one that its name tells")
	}
	read, err := parseCommit(id, commitBody)
	if err != nil {
		return nil, err
	}
	found := &proof{tree: read.tree, what: "the commit " + id, payload: read.payload, signature: read.signature}
	if commitID.MatchString(ref) {
		if ref != id || tagBody != nil {
			return nil, fmt.Errorf("the commit is %s, not %s", id, ref)
		}
		return found, nil
	}
	found.what = "the commit of the tag " + ref + ", not the tag itself,"
	if tagBody == nil {
		return found, nil
	}
	named, err := parseTag(tagBody)
	switch {
	case err != nil:
		return nil, err
	case named.name != ref:
		// Somebody gave the name of a version to another one.
		return nil, fmt.Errorf("the tag %s holds the tag %q: it was renamed", ref, named.name)
	case named.kind != kindCommit || named.object != id:
		return nil, fmt.Errorf("the tag %s names a %s, not the commit %s", ref, named.kind, id)
	}
	if named.signature != nil {
		// What signs the version decides, even when the commit has a good signature.
		found.what, found.payload, found.signature = "the tag "+ref, named.payload, named.signature
	}
	return found, nil
}
