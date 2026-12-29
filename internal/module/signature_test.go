// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package module

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"golang.org/x/crypto/ssh"

	"github.com/opentofa/opentofa/internal/module/moduletest"
	"github.com/opentofa/opentofa/internal/provider/registry/registrytest"
)

const (
	repository = "github.com/org/modules"
	treeID     = "0123456789012345678901234567890123456789"
	person     = "Somebody <somebody@example.org> 1700000000 +0000\n"
)

// trust writes keys in files and trusts them for a name.
func trust(t *testing.T, name string, keys ...string) Trust {
	t.Helper()
	trusted := Trust{Name: name, From: "main.hcl:1"}
	for _, key := range keys {
		file, err := os.CreateTemp(t.TempDir(), "key-*")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.WriteString(key); err == nil {
			err = file.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		trusted.Files = append(trusted.Files, file.Name())
	}
	return trusted
}

func commitText(key moduletest.Signer) []byte {
	header, message := "tree "+treeID+"\nauthor "+person+"committer "+person, "\nA commit\n\nwith two paragraphs\n"
	if key == nil {
		return []byte(header + message)
	}
	signature := strings.ReplaceAll(strings.TrimSuffix(key.Sign([]byte(header+message)), "\n"), "\n", "\n ")
	return []byte(header + "gpgsig " + signature + "\n" + message)
}

func tagText(name, commit string, key moduletest.Signer) []byte {
	text := "object " + commit + "\ntype commit\ntag " + name + "\ntagger " + person + "\nA version\n"
	if key != nil {
		text += key.Sign([]byte(text))
	}
	return []byte(text)
}

func TestObjectID(t *testing.T) {
	// They are those that git hash-object tells.
	for like, want := range map[string]string{
		treeID:                  "ce013625030ba8dba906f756967f9e9ca394464a",
		strings.Repeat("0", 64): "2cf8d83d9ee29543b34a87727421fdecb7e3f3a183d337639025de576db9ebb4",
	} {
		if got := objectID(like, "blob", []byte("hello\n")); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestSigner(t *testing.T) {
	const ref = "v1.0.0"
	pgp, ssh, other := moduletest.NewPGP(t), moduletest.NewSSH(t), moduletest.NewSSH(t)
	expired := &moduletest.PGP{Key: registrytest.NewKey(t, 2*time.Hour, time.Hour), After: time.Minute}
	late := &moduletest.PGP{Key: expired.Key, After: 90 * time.Minute}
	revoked := moduletest.NewPGP(t)
	if err := revoked.Entity.RevokeKey(packet.KeyCompromised, "", nil); err != nil {
		t.Fatal(err)
	}
	file := moduletest.NewSSH(t)
	file.Namespace = "file"
	trusted := []Trust{trust(t, "github.com/org", pgp.Public(), "# keys\n"+ssh.Public()+"\n"+file.Public(), expired.Public(), revoked.Public())}

	tests := []struct {
		name        string
		commit, tag moduletest.Signer
		light       bool
		trusted     []Trust
		what, want  string
	}{
		{"tag with OpenPGP", nil, pgp, false, trusted, "the tag v1.0.0", ""},
		{"tag with SSH", nil, ssh, false, trusted, "the tag v1.0.0", ""},
		{"lightweight tag of a commit with OpenPGP", pgp, nil, true, trusted, "the commit of the tag", ""},
		{"tag without a signature of a commit with SSH", ssh, nil, false, trusted, "the commit of the tag", ""},
		{"key that has expired since", nil, expired, false, trusted, "the tag", ""},
		{"key that had expired", nil, late, false, trusted, "", "had expired"},
		{"revoked key", nil, revoked, false, trusted, "", "is revoked"},
		{"nothing", nil, nil, true, trusted, "", "neither its tag nor its commit is signed"},
		{"nothing with a tag", nil, nil, false, trusted, "", "neither its tag nor its commit is signed"},
		{"no key", nil, ssh, false, nil, "", "no key is trusted for github.com/org/modules"},
		{"no key for this repository", nil, ssh, false, []Trust{trust(t, "github.com/organisation", ssh.Public()), trust(t, "github.com/org/mod", ssh.Public())}, "", "no key is trusted"},
		{"unknown key", nil, other, false, trusted, "", "It is not one of the keys that are trusted for github.com/org, at main.hcl:1"},
		{"signature of something else than git", nil, file, false, trusted, "", `made for "file"`},
		// The signature on the version decides.
		{"tag with an unknown key of a good commit", ssh, other, false, trusted, "", "It is not one of the keys"},
		{"key of the organisation, and the repository has its own", nil, ssh, false, append([]Trust{trust(t, repository, pgp.Public())}, trusted...), "", "It is not one of the keys that are trusted for " + repository},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commit := commitText(tt.commit)
			id := objectID(treeID, kindCommit, commit)
			var tag []byte
			if !tt.light {
				tag = tagText(ref, id, tt.tag)
			}
			found, err := prove(ref, id, commit, tag)
			if err != nil {
				t.Fatal(err)
			}
			signer, err := found.signer(repository, tt.trusted)
			if tt.want != "" {
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("got %+v and %v, want an error with %q", signer, err, tt.want)
				}
				return
			}
			key := tt.tag
			if key == nil {
				key = tt.commit
			}
			if err != nil || signer.Fingerprint != key.Fingerprint() || !strings.HasPrefix(found.what, tt.what) || found.tree != treeID {
				t.Errorf("got %+v, %+v and %v", found, signer, err)
			}
		})
	}
}

// TestAlteredObjects changes each part of what is signed.
func TestAlteredObjects(t *testing.T) {
	const ref = "v1.0.0"
	for name, key := range map[string]moduletest.Signer{"OpenPGP": moduletest.NewPGP(t), "SSH": moduletest.NewSSH(t)} {
		trusted := []Trust{trust(t, repository, key.Public())}
		refused := func(what string, commit, tag []byte) {
			t.Helper()
			id := objectID(treeID, kindCommit, commit)
			if tag != nil {
				// The altered tag names the altered commit, as a server would do.
				tag = bytes.Replace(tag, []byte("COMMIT"), []byte(id), 1)
			}
			found, err := prove(ref, id, commit, tag)
			if err == nil {
				_, err = found.signer(repository, trusted)
			}
			var unproven *errUnproven
			if err == nil || errors.As(err, &unproven) {
				t.Errorf("%s, %s: got %v, want a refusal that nobody can accept", name, what, err)
			}
		}
		good := commitText(key)
		for _, change := range [][2]string{{treeID, strings.Repeat("1", 40)}, {"A commit", "Another one"}, {"author Somebody", "author Nobody"}, {"gpgsig ", "encoding x\ngpgsig "}} {
			refused(change[0], bytes.Replace(good, []byte(change[0]), []byte(change[1]), 1), nil)
		}
		tag := tagText(ref, objectID(treeID, kindCommit, good), key)
		refused("commit of the tag", commitText(nil), bytes.Replace(tag, []byte(objectID(treeID, kindCommit, good)), []byte("COMMIT"), 1))
		// A good signature on another tag, whose name was changed.
		other := tagText("v0.9.0", objectID(treeID, kindCommit, good), key)
		if _, err := prove(ref, objectID(treeID, kindCommit, good), good, other); err == nil || !strings.Contains(err.Error(), "it was renamed") {
			t.Errorf("%s: got %v, want an error about the name", name, err)
		}
		refused("name of the tag", good, bytes.Replace(other, []byte("tag v0.9.0"), []byte("tag v1.0.0"), 1))
		refused("two signatures", bytes.Replace(good, []byte("gpgsig "), []byte("gpgsig x\ngpgsig "), 1), nil)
	}
}

// securityKey signs as a key on a device, which tells whether somebody touched it.
type securityKey struct {
	t       *testing.T
	private ed25519.PrivateKey
	flags   byte
}

const application = "ssh:"

func (k securityKey) PublicKey() ssh.PublicKey {
	public := k.private.Public().(ed25519.PublicKey)
	key, err := ssh.ParsePublicKey(ssh.Marshal(struct {
		Kind        string
		Public      []byte
		Application string
	}{ssh.KeyAlgoSKED25519, public, application}))
	if err != nil {
		k.t.Fatal(err)
	}
	return key
}

func (k securityKey) Sign(_ io.Reader, content []byte) (*ssh.Signature, error) {
	of, digest := sha256.Sum256([]byte(application)), sha256.Sum256(content)
	rest := []byte{k.flags, 0, 0, 0, 1}
	signed := slices.Concat(of[:], rest, digest[:])
	return &ssh.Signature{Format: ssh.KeyAlgoSKED25519, Blob: ed25519.Sign(k.private, signed), Rest: rest}, nil
}

// TestKindsOfSSH refuses the good signatures that prove too little.
func TestKindsOfSSH(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	large, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	old, err := ssh.NewSignerFromKey(large)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		signer ssh.Signer
		want   string
	}{
		{"touched", securityKey{t, private, 1}, ""},
		{"not touched", securityKey{t, private, 0}, "nobody touched the security key"},
		{"RSA with SHA-1", old, "it uses SHA-1"},
	} {
		key := moduletest.NewSSHFrom(tt.signer)
		commit := commitText(key)
		found, err := prove("v1", objectID(treeID, kindCommit, commit), commit, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = found.signer(repository, []Trust{trust(t, repository, key.Public())})
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: got %v, want %q", tt.name, err, tt.want)
		}
	}
}

func TestProveRefuses(t *testing.T) {
	commit := commitText(nil)
	id := objectID(treeID, kindCommit, commit)
	other := strings.Repeat("a", 40)
	for _, tt := range []struct {
		name, ref, id string
		commit, tag   []byte
		want          string
	}{
		{"commit that is not the one that is named", "v1", other, commit, nil, "is not the one that its name tells"},
		{"another commit", other, id, commit, nil, "not " + other},
		{"tag of another commit", "v1", id, commit, tagText("v1", other, nil), "not the commit"},
		{"tag of a tree", "v1", id, commit, bytes.Replace(tagText("v1", id, nil), []byte("type commit"), []byte("type tree"), 1), "names a tree"},
		{"not a tag", "v1", id, commit, []byte("x"), "not a tag of Git"},
		{"not a commit", "v1", objectID(treeID, kindCommit, []byte("author x\n\n")), []byte("author x\n\n"), nil, "not a commit of Git"},
	} {
		if _, err := prove(tt.ref, tt.id, tt.commit, tt.tag); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want an error with %q", tt.name, err, tt.want)
		}
	}
}

func TestKeyFiles(t *testing.T) {
	key := moduletest.NewPGP(t)
	var private strings.Builder
	writer, err := armor.Encode(&private, openpgp.PrivateKeyType, nil)
	if err == nil {
		err = key.Entity.SerializePrivate(writer, nil)
	}
	if err = errors.Join(err, writer.Close()); err != nil {
		t.Fatal(err)
	}
	ssh := moduletest.NewSSH(t).Public()
	for _, tt := range []struct{ name, text, want string }{
		{"empty", "\n# nothing\n", "has no key"},
		{"empty block", "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n=twTO\n-----END PGP PUBLIC KEY BLOCK-----\n", "has no key"},
		{"private key", private.String(), "is a private key"},
		{"private key of SSH", "-----BEGIN OPENSSH PRIVATE KEY-----\n", "is a private key"},
		{"two keys", key.Public() + "\n" + moduletest.NewPGP(t).Public(), "put each one in its file"},
		{"cut key", key.Public()[:200], "is not an OpenPGP key"},
		{"allowed signers", "me@example.org " + ssh, "each one on a line"},
		{"something else", "hello", "each one on a line"},
		{"weak key", "ssh-dss AAAAB3NzaC1kc3MAAAAA", "each one on a line"},
	} {
		if keys, err := keysFor(repository, []Trust{trust(t, repository, tt.text)}); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %+v and %v, want an error with %q", tt.name, keys, err, tt.want)
		}
	}
	if _, err := keysFor(repository, []Trust{{Name: repository, Files: []string{"/nowhere/key.pub"}}}); err == nil || err.Error() != "the key /nowhere/key.pub: no such file or directory" {
		t.Errorf("got %v", err)
	}
}

// TestProgramSignatures reads what git and ssh-keygen write.
func TestProgramSignatures(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen is not there")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	run := func(name string, arguments ...string) []byte {
		t.Helper()
		command := exec.Command(name, arguments...)
		command.Dir = dir
		output, err := command.Output()
		if err != nil {
			t.Fatalf("%s %v: %v", name, arguments, err)
		}
		return output
	}
	for _, kind := range []string{"ed25519", "rsa", "ecdsa"} {
		key := filepath.Join(dir, kind)
		run("ssh-keygen", "-q", "-t", kind, "-N", "", "-f", key)
		repo := filepath.Join(dir, kind+"-repo")
		run("git", "init", "--quiet", repo)
		git := func(arguments ...string) []byte {
			return run("git", append([]string{"-C", repo, "-c", "user.name=Me", "-c", "user.email=me@example.org", "-c", "gpg.format=ssh", "-c", "user.signingkey=" + key}, arguments...)...)
		}
		git("commit", "--quiet", "--allow-empty", "--allow-empty-message", "-S", "-m", "")
		git("tag", "-s", "-m", "one", "v1.0.0")
		git("tag", "light")
		commit, tag := git("cat-file", "commit", "HEAD"), git("cat-file", "tag", "v1.0.0")
		id := strings.TrimSpace(string(git("rev-parse", "HEAD")))
		trusted := []Trust{{Name: repository, Files: []string{key + ".pub"}}}
		for ref, body := range map[string][]byte{"v1.0.0": tag, "light": nil} {
			found, err := prove(ref, id, commit, body)
			if err != nil {
				t.Fatal(err)
			}
			if signer, err := found.signer(repository, trusted); err != nil || !strings.HasPrefix(signer.Fingerprint, "SHA256:") {
				t.Errorf("%s, %s: got %+v and %v", kind, ref, signer, err)
			}
		}
	}
}
