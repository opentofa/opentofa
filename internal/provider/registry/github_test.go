// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/module"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/provider/registry/registrytest"
)

const repository = "github.com/org/tofu-demo"

// newGitHub returns a world whose provider comes from the releases of a repository, and a
// function that trusts keys for it.
func newGitHub(t *testing.T) (*world, func(keys ...*registrytest.Key) func(*registry.Installer)) {
	t.Helper()
	w := newWorld(t)
	address, err := registry.ParseAddress(repository)
	if err != nil {
		t.Fatal(err)
	}
	if w.address, err = address.Named("demo"); err != nil {
		t.Fatal(err)
	}
	return w, func(keys ...*registrytest.Key) func(*registry.Installer) {
		one := module.Trust{Name: "github.com/org", From: "main.hcl:1"}
		for _, key := range keys {
			path := filepath.Join(t.TempDir(), "key.asc")
			if err := os.WriteFile(path, []byte(key.Text()), 0o600); err != nil {
				t.Fatal(err)
			}
			one.Files = append(one.Files, path)
		}
		publishers := module.Publishers{}
		if len(keys) > 0 {
			publishers = append(publishers, one)
		}
		// The user has tokens for registries that have the names of GitHub: none is sent.
		tokens := registry.Tokens{"": "a", "github.com": "b", "api.github.com": "c", "release-assets.githubusercontent.com": "d"}
		return func(i *registry.Installer) {
			i.Publishers, i.Transport, i.Tokens = publishers, w.server.GitHub(), tokens
		}
	}
}

func (w *world) attach(version string, change func(files map[string][]byte)) {
	w.Helper()
	release := w.release(version)
	release.Name = "demo"
	files := w.server.Files(release)
	if change != nil {
		change(files)
	}
	w.server.Attach("org/tofu-demo", "v"+version, files)
}

func demoFile(rest string) string { return "terraform-provider-demo_1.0.0_" + rest }

var thisArchive = registry.ThisPlatform.String() + ".zip"

func TestInstallFromGitHub(t *testing.T) {
	w, trusting := newGitHub(t)
	for _, version := range []string{"1.0.0", "1.1.0", "2.0.0", "2.1.0-rc1"} {
		w.attach(version, nil)
	}
	// Releases of something else.
	w.server.Attach("org/tofu-demo", "v3.0.0", map[string][]byte{"modules.tar.gz": nil})
	w.server.Attach("org/tofu-demo", "nightly", nil)
	trust := trusting(w.key)
	if said := w.mustInstall(trust, "~> 1.0"); !strings.Contains(said, repository+"//demo 1.1.0: installed, signed by "+w.key.Fingerprint()) {
		t.Errorf("got %q", said)
	}
	if lock := w.lock(); lock == nil || lock.Version != "1.1.0" || lock.SignedBy != w.key.Fingerprint() || len(lock.Hashes) != 3 {
		t.Errorf("got %+v, want the hashes of the files and of the two archives", lock)
	}
	if text, err := w.program("~> 1.0"); err != nil || text != "program 1.1.0" {
		t.Errorf("got %q and %v", text, err)
	}
	if w.server.GotCredentials() {
		t.Error("a request had credentials")
	}
	w.server.Asked()
	if said := w.mustInstall(trust, "~> 1.0"); !strings.Contains(said, "already installed") || len(w.server.Asked()) > 0 {
		t.Errorf("got %q, want no request", said)
	}
	// What is locked needs no list of the versions.
	w.cache = t.TempDir()
	w.mustInstall(trust, "~> 1.0")
	if asked := w.server.Asked(); slices.ContainsFunc(asked, func(path string) bool { return strings.HasPrefix(path, "/repos/") }) {
		t.Errorf("got %q, want only the files", asked)
	}
	w.mustInstall(func(i *registry.Installer) { trust(i); i.Upgrade = true }, "")
	if lock := w.lock(); lock.Version != "2.0.0" {
		t.Errorf("got %s, want the newest version", lock.Version)
	}
}

// A tag can have no v before its version.
func TestInstallFromAnotherTag(t *testing.T) {
	w, trusting := newGitHub(t)
	release := w.release("1.0.0")
	release.Name = "demo"
	w.server.Attach("org/tofu-demo", "1.0.0", w.server.Files(release))
	w.mustInstall(trusting(w.key), "")
}

// A provider made for tofa can have another name. Its files are read first.
func TestInstallWithTheNamesOfTofa(t *testing.T) {
	for _, tt := range []struct{ start, tag string }{
		{"tofa-demo-provider", "v1.0.0"}, {"tofa-demo-provider", "1.0.0"}, {"tofa-provider-demo", "v1.0.0"},
	} {
		t.Run(tt.start+" "+tt.tag, func(t *testing.T) {
			w, trusting := newGitHub(t)
			release := w.release("1.0.0")
			release.Name, release.Start = "demo", tt.start
			files := w.server.Files(release)
			other := w.release("1.0.0")
			other.Name, other.Program = "demo", []byte("another program")
			for name, content := range w.server.Files(other) {
				files[name] = content
			}
			w.server.Attach("org/tofu-demo", tt.tag, files)
			trust := trusting(w.key)
			if said := w.mustInstall(trust, ""); !strings.Contains(said, "installed, signed by "+w.key.Fingerprint()) {
				t.Errorf("got %q", said)
			}
			if text, err := w.program(""); err != nil || text != "program 1.0.0" {
				t.Errorf("got %q and %v", text, err)
			}
			if lock := w.lock(); len(lock.Hashes) != 3 {
				t.Errorf("got %q, want the hashes of the files and of the two archives", lock.Hashes)
			}
			// Without the list of the versions too.
			w.cache = t.TempDir()
			w.mustInstall(trust, "")
			files[tt.start+"_1.0.0_"+thisArchive][40] ^= 1
			w.server.Attach("org/tofu-demo", tt.tag, files)
			w.cache = t.TempDir()
			_, err := w.install(trust, "")
			w.wantError(err, "the archive was altered")
		})
	}
}

func TestInstallFromGitHubRefuses(t *testing.T) {
	const day = 24 * time.Hour
	other := registrytest.NewKey(t, day, 0)
	old := registrytest.NewKey(t, day, time.Hour)
	for name, tt := range map[string]struct {
		change  func(files map[string][]byte, key *registrytest.Key)
		trusted []*registrytest.Key
		want    string
	}{
		"altered archive": {func(files map[string][]byte, _ *registrytest.Key) { files[demoFile(thisArchive)][40] ^= 1 }, nil, "the archive was altered"},
		"altered sums":    {func(files map[string][]byte, _ *registrytest.Key) { files[demoFile("SHA256SUMS")][0] ^= 1 }, nil, "the signature of the sums, from"},
		"altered signature": {func(files map[string][]byte, _ *registrytest.Key) {
			files[demoFile("SHA256SUMS.sig")] = []byte("no")
		}, nil, "a key that tofa cannot read"},
		"other key": {nil, []*registrytest.Key{other}, "It is not one of the OpenPGP keys that are trusted for github.com/org, at main.hcl:1:\n  " + other.Fingerprint()},
		"signed after the key ended": {func(files map[string][]byte, _ *registrytest.Key) {
			files[demoFile("SHA256SUMS.sig")] = old.Sign(files[demoFile("SHA256SUMS")], 2*time.Hour)
		}, []*registrytest.Key{old}, "had expired"},
		"not signed": {func(files map[string][]byte, _ *registrytest.Key) { delete(files, demoFile("SHA256SUMS.sig")) }, nil, "are not signed: nothing proves who made it\nTo use the provider without any proof of who made it, accept it with:\n  tofa init -allow-unsigned=" + repository},
		"no key":     {nil, []*registrytest.Key{}, "no key is trusted for " + repository},
		"other version": {func(files map[string][]byte, key *registrytest.Key) {
			// The owner of the repository gives an older version, well signed, as this one.
			sums := []byte(strings.ReplaceAll(string(files[demoFile("SHA256SUMS")]), "1.0.0", "0.9.0"))
			files[demoFile("SHA256SUMS")], files[demoFile("SHA256SUMS.sig")] = sums, key.Sign(sums, time.Second)
		}, nil, "the sums of the publisher have no " + demoFile(thisArchive)},
		"no sums":     {func(files map[string][]byte, _ *registrytest.Key) { delete(files, demoFile("SHA256SUMS")) }, nil, "no release has the files of a provider"},
		"no platform": {func(files map[string][]byte, _ *registrytest.Key) { delete(files, demoFile(thisArchive)) }, nil, "is not made for"},
	} {
		t.Run(name, func(t *testing.T) {
			w, trusting := newGitHub(t)
			w.attach("1.0.0", func(files map[string][]byte) {
				if tt.change != nil {
					tt.change(files, w.key)
				}
			})
			keys := tt.trusted
			if keys == nil {
				keys = []*registrytest.Key{w.key}
			}
			_, err := w.install(trusting(keys...), "")
			w.wantError(err, tt.want)
			if lock, files := w.lock(), w.installed(); lock != nil || len(files) > 0 {
				t.Errorf("got %+v and %q, want nothing", lock, files)
			}
		})
	}
}

// A published version does not change, even when its owner signs it again.
func TestMovedReleaseOfGitHub(t *testing.T) {
	w, trusting := newGitHub(t)
	w.attach("1.0.0", nil)
	trust := trusting(w.key)
	w.mustInstall(trust, "")
	release := w.release("1.0.0")
	release.Name, release.Program = "demo", []byte("another program")
	w.server.Attach("org/tofu-demo", "v1.0.0", w.server.Files(release))
	w.cache = t.TempDir()
	_, err := w.install(trust, "")
	w.wantError(err, "has not the sum of .tofa.lock.hcl")
	_, err = w.install(func(i *registry.Installer) { trust(i); i.Upgrade = true }, "")
	w.wantError(err, "has not the sum of .tofa.lock.hcl")
	if files := w.installed(); len(files) > 0 {
		t.Errorf("got %q, want nothing", files)
	}
}

func TestUnsignedReleaseOfGitHub(t *testing.T) {
	w, trusting := newGitHub(t)
	w.attach("1.0.0", nil)
	accept := func(i *registry.Installer) { trusting()(i); i.Unsigned = []registry.Address{w.address} }
	if said := w.mustInstall(accept, ""); !strings.Contains(said, "NOT VERIFIED") || !w.lock().Unsigned || w.lock().SignedBy != "" {
		t.Errorf("got %q and %+v", said, w.lock())
	}
	// It is remembered for this version only.
	w.cache = t.TempDir()
	w.mustInstall(trusting(), "")
	w.attach("1.1.0", nil)
	_, err := w.install(func(i *registry.Installer) { trusting()(i); i.Upgrade = true }, "")
	w.wantError(err, "no key is trusted")
	// With a key, the same version is checked when it is downloaded.
	w.cache = t.TempDir()
	w.mustInstall(trusting(w.key), "")
	if lock := w.lock(); lock.Unsigned || lock.SignedBy != w.key.Fingerprint() {
		t.Errorf("got %+v, want the key", lock)
	}
	// What was signed is not accepted without a signature.
	w.attach("1.0.0", func(files map[string][]byte) { delete(files, demoFile("SHA256SUMS.sig")) })
	w.server.Handle("/org/tofu-demo/releases/download/v1.0.0/"+demoFile("SHA256SUMS.sig"), http.NotFound)
	w.cache = t.TempDir()
	_, err = w.install(func(i *registry.Installer) { trusting(w.key)(i); i.Unsigned = []registry.Address{w.address} }, "")
	w.wantError(err, "and now the sums of the release are not signed")
}

// A key that is no longer declared does not count, even for what is in the cache.
func TestKeyThatIsNoLongerTrusted(t *testing.T) {
	w, trusting := newGitHub(t)
	w.attach("1.0.0", nil)
	w.mustInstall(trusting(w.key), "")
	for _, trust := range []func(*registry.Installer){trusting(), trusting(registrytest.NewKey(t, time.Hour, 0))} {
		_, err := w.install(trust, "")
		w.wantError(err, "is not one of the keys that are trusted for "+repository)
	}
	if err := w.key.Entity.RevokeKey(1, "gone", nil); err != nil {
		t.Fatal(err)
	}
	_, err := w.install(trusting(w.key), "")
	w.wantError(err, "is not one of the keys that are trusted")

	// Nobody accepted what a lock file has without telling who did.
	w, trusting = newGitHub(t)
	w.attach("1.0.0", nil)
	w.mustInstall(trusting(w.key), "")
	path := filepath.Join(w.dir, registry.LockFile)
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := slices.DeleteFunc(strings.Split(string(text), "\n"), func(line string) bool { return strings.Contains(line, "signed_by") })
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = w.install(trusting(), "")
	w.wantError(err, "no key is trusted")
}

// A saved plan only has the hashes of what was checked.
func TestInstallLockedWithoutKeys(t *testing.T) {
	w, trusting := newGitHub(t)
	w.attach("1.0.0", nil)
	alone := func(i *registry.Installer) { i.Transport = w.server.GitHub() }
	_, err := w.install(alone, "")
	w.wantError(err, "nothing tells whom to trust")
	w.mustInstall(trusting(w.key), "")
	before := *w.lock()
	w.cache = t.TempDir()
	w.mustInstall(alone, "")
	if after := w.lock(); after.SignedBy != before.SignedBy || !slices.Equal(after.Hashes, before.Hashes) {
		t.Errorf("got %+v, want %+v", after, before)
	}
}

func TestAnswersOfGitHub(t *testing.T) {
	w, trusting := newGitHub(t)
	_, err := w.install(trusting(w.key), "")
	w.wantError(err, "GitHub has no public repository with this name")

	w.server.Handle("/repos/org/tofu-demo/releases", func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("X-RateLimit-Remaining", "0")
		rw.Header().Set("X-RateLimit-Reset", "1893456000")
		rw.WriteHeader(http.StatusForbidden)
	})
	_, err = w.install(trusting(w.key), "")
	w.wantError(err, "too many requests from this address: try again after ")

	// The versions are on several pages.
	w.attach("1.0.0", nil)
	page := func(first, n int) string {
		var list []string
		for i := range n {
			list = append(list, fmt.Sprintf(`{"tag_name": "v1.%d.0", "assets": []}`, first+i))
		}
		return strings.Join(list, ",")
	}
	w.server.Handle("/repos/org/tofu-demo/releases", func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "1" {
			_, _ = fmt.Fprintf(rw, "[%s]", page(1, 100))
			return
		}
		_, _ = fmt.Fprintf(rw, `[{"tag_name": "v1.0.0", "assets": [{"name": %q}, {"name": %q}]}]`, demoFile("SHA256SUMS"), demoFile(thisArchive))
	})
	w.mustInstall(trusting(w.key), "")
}

func TestAddressOfARepository(t *testing.T) {
	for text, want := range map[string]string{
		"github.com/Org/terraform-provider-demo":       "github.com/org/terraform-provider-demo",
		"github.com/org/terraform-provider-demo.git":   "github.com/org/terraform-provider-demo",
		"github.com/org/terraform-provider-demo//demo": "github.com/org/terraform-provider-demo",
		"github.com/org/terraform-provider-demo//else": "github.com/org/terraform-provider-demo//else",
		"github.com/org/tofa-demo-provider":            "github.com/org/tofa-demo-provider",
		"github.com/org/tofa-demo-provider//demo":      "github.com/org/tofa-demo-provider",
		"github.com/org/tofa-provider-demo":            "github.com/org/tofa-provider-demo",
		"github.com/org/tofa-provider-demo//demo":      "github.com/org/tofa-provider-demo",
		"github.com/org/tofa-demo-provider//else":      "github.com/org/tofa-demo-provider//else",
		"github.com/org/tofa--provider":                "github.com/org/tofa--provider//local",
		"github.com/org/tofa-provider":                 "github.com/org/tofa-provider//local",
		"github.com/org/tofu-demo":                     "github.com/org/tofu-demo//local",
		"github.com/org/tofu.demo_2//demo":             "github.com/org/tofu.demo_2//demo",
	} {
		address, err := registry.ParseAddress(text)
		if err == nil {
			address, err = address.Named("local")
		}
		if err != nil || address.String() != want {
			t.Errorf("%s: got %s and %v, want %s", text, address, err, want)
		}
		if again, err := registry.ParseAddress(address.String()); err != nil || again != address {
			t.Errorf("%s: got %+v and %v, want %+v", address, again, err, address)
		}
	}
	for _, text := range []string{"github.com/org", "github.com/org/", "github.com/org/..", "github.com/org/a/b", "github.com/-org/a", "github.com/org/a//", "github.com/org/a//b/c", "github.com/org/a//../b", "github.com/org/a?ref=b"} {
		if address, err := registry.ParseAddress(text); err == nil {
			t.Errorf("%s: got %+v, want an error", text, address)
		}
	}
	address, err := registry.ParseAddress("github.com/org/tofu-demo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := address.Named("Demo"); err == nil {
		t.Error("a name with a capital letter must be refused")
	}
}
