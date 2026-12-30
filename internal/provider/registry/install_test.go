// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/provider/registry/registrytest"
)

// world is a registry, with a configuration and a cache.
type world struct {
	*testing.T
	server     *registrytest.Server
	key        *registrytest.Key
	dir, cache string
	address    registry.Address
	// onMachine tells that the provider runs on a machine.
	onMachine bool
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{T: t, server: registrytest.NewServer(t), key: registrytest.NewKey(t, 24*time.Hour, 0), dir: t.TempDir()}
	t.Setenv(registry.CacheVariable, t.TempDir())
	var err error
	if w.cache, err = registry.CacheDir(registry.Providers); err != nil {
		t.Fatal(err)
	}
	if w.address, err = registry.ParseAddress(w.server.Host() + "/org/test"); err != nil {
		t.Fatal(err)
	}
	return w
}

// release returns a version for this platform and another one.
func (w *world) release(version string) registrytest.Release {
	return registrytest.Release{
		Name: "org/test", Version: version, Platforms: []string{registry.ThisPlatform.String(), "plan9_mips"}, Program: []byte("program " + version), Key: w.key,
	}
}

func (w *world) constraint(text string) registry.Constraint {
	w.Helper()
	if text == "" {
		return registry.Constraint{}
	}
	constraint, err := registry.ParseConstraint(text)
	if err != nil {
		w.Fatal(err)
	}
	return constraint
}

// installIn installs providers and keeps their versions in a directory.
func installIn(ctx context.Context, dir string, installer *registry.Installer, needed []registry.Requirement) error {
	return registry.Update(ctx, dir, func(locked *registry.Locked) (err error) {
		locked.Providers, err = installer.Install(ctx, needed, locked.Providers)
		return err
	})
}

// install installs the provider with some constraints, and returns what it
// said.
func (w *world) install(change func(*registry.Installer), constraints ...string) (string, error) {
	w.Helper()
	var said strings.Builder
	installer := &registry.Installer{
		Cache: w.cache, Platform: registry.ThisPlatform, Transport: w.server.Transport(),
		Say: func(text string) { said.WriteString(text + "\n") },
	}
	if change != nil {
		change(installer)
	}
	var needed []registry.Requirement
	for _, text := range constraints {
		needed = append(needed, registry.Requirement{Address: w.address, Constraint: w.constraint(text), From: "main.hcl:1", OnMachine: w.onMachine})
	}
	err := installIn(w.Context(), w.dir, installer, needed)
	return said.String(), err
}

func (w *world) mustInstall(change func(*registry.Installer), constraints ...string) string {
	w.Helper()
	said, err := w.install(change, constraints...)
	if err != nil {
		w.Fatal(err)
	}
	return said
}

func (w *world) lock() *registry.Lock {
	w.Helper()
	locks, err := registry.ReadLocks(w.dir)
	if err != nil {
		w.Fatal(err)
	}
	return locks[w.address.String()]
}

// program returns what the installed program holds.
func (w *world) program(constraint string) (string, error) {
	w.Helper()
	path, err := registry.NewInstalled(w.dir).Program(w.address, w.constraint(constraint))
	if err != nil {
		return "", err
	}
	text, err := os.ReadFile(path)
	return string(text), err
}

// installed returns the files of the cache, without the directories.
func (w *world) installed() []string {
	w.Helper()
	var files []string
	err := filepath.WalkDir(w.cache, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		w.Fatal(err)
	}
	return files
}

func (w *world) wantError(err error, want string) {
	w.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		w.Errorf("got %v, want an error with %q", err, want)
	}
}

func TestInstall(t *testing.T) {
	w := newWorld(t)
	for _, version := range []string{"1.0.0", "1.1.0", "2.0.0"} {
		w.server.Publish(w.release(version))
	}
	_, err := w.program("")
	w.wantError(err, "is not installed: run tofa init")

	// The module and its caller ask for the same provider.
	said := w.mustInstall(nil, "~> 1.0", "< 2.0.0, != 1.1.0")
	if !strings.Contains(said, "1.0.0: installed, signed by "+w.key.Fingerprint()) {
		t.Errorf("got %q", said)
	}
	lock := w.lock()
	if lock.Version != "1.0.0" || lock.Constraints != "< 2.0.0, != 1.1.0, ~> 1.0" || lock.SignedBy != w.key.Fingerprint() || len(lock.Hashes) != 3 {
		t.Errorf("got %+v, want the hash of the files and those of the archives of the two platforms", lock)
	}
	if text, err := w.program("~> 1.0"); err != nil || text != "program 1.0.0" {
		t.Errorf("got %q and %v", text, err)
	}

	// Once locked and installed, nothing is asked to the network.
	w.server.Asked()
	if said = w.mustInstall(nil, "~> 1.0"); !strings.Contains(said, "already installed") || len(w.server.Asked()) > 0 {
		t.Errorf("got %q, want no download", said)
	}
	if lock := w.lock(); lock.Version != "1.0.0" || lock.Constraints != "~> 1.0" {
		t.Errorf("got %+v, want the version that is locked", lock)
	}
	w.mustInstall(func(i *registry.Installer) { i.Upgrade = true }, "~> 1.0")
	if text, err := w.program(""); err != nil || text != "program 1.1.0" {
		t.Errorf("got %q and %v, want the newest version that fits", text, err)
	}

	// Another version than the one that is locked.
	_, err = w.program("2.0.0")
	w.wantError(err, "does not fit 2.0.0: run tofa init -upgrade")
	_, err = w.install(nil, "2.0.0")
	w.wantError(err, "tofa init -upgrade chooses another one\n  main.hcl:1 asks for 2.0.0")

	w.mustInstall(nil)
	if lock := w.lock(); lock != nil {
		t.Errorf("got %+v, want nothing locked", lock)
	}
}

func TestInstallRefuses(t *testing.T) {
	const day = 24 * time.Hour
	tests := []struct {
		name string
		// change changes what the registry gives, once the version is published.
		change      func(*world, registrytest.Release)
		constraints []string
		want        string
	}{
		{"altered archive", func(w *world, r registrytest.Release) {
			w.server.Bytes(r.Path(registry.ThisPlatform.String()), registrytest.Archive(w.T, map[string]string{"terraform-provider-test": "altered"}))
		}, nil, "the archive was altered"},
		{"altered sums", func(w *world, r registrytest.Release) {
			w.server.Bytes(r.Path("SHA256SUMS"), []byte(strings.Repeat("0", 64)+"  terraform-provider-test_1.0.0_"+registry.ThisPlatform.String()+".zip\n"))
		}, nil, "the signature is wrong"},
		{"missing signature", func(w *world, r registrytest.Release) {
			w.server.Handle(r.Path("SHA256SUMS.sig"), http.NotFound)
		}, nil, "the signature of the sums: not found"},
		{"signature of somebody else", func(w *world, r registrytest.Release) {
			w.server.Bytes(r.Path("SHA256SUMS.sig"), registrytest.NewKey(w.T, day, 0).Sign([]byte("sums"), time.Hour))
		}, nil, "no key that the registry gives"},
		{"no key", func(w *world, r registrytest.Release) {
			r.Key = nil
			w.server.Publish(r)
		}, nil, "use tofa init -allow-unsigned=127.0.0.1:"},
		{"files of another version", func(w *world, _ registrytest.Release) {
			old := w.release("0.9.0")
			w.server.Publish(old)
			w.server.Handle("/v1/providers/org/test/1.0.0/download/"+strings.Replace(registry.ThisPlatform.String(), "_", "/", 1), func(out http.ResponseWriter, in *http.Request) {
				http.Redirect(out, in, "/v1/providers/org/test/0.9.0/download/"+strings.Replace(registry.ThisPlatform.String(), "_", "/", 1), http.StatusFound)
			})
		}, nil, `gives the file "terraform-provider-test_0.9.0_`},
		{"redirect to http", func(w *world, r registrytest.Release) {
			w.server.Handle(r.Path(registry.ThisPlatform.String()), func(out http.ResponseWriter, in *http.Request) {
				http.Redirect(out, in, "http://"+w.server.Host()+"/archive.zip", http.StatusFound)
			})
		}, nil, "only https is allowed"},
		{"interrupted download", func(w *world, r registrytest.Release) {
			w.server.Handle(r.Path(registry.ThisPlatform.String()), func(out http.ResponseWriter, _ *http.Request) {
				out.Header().Set("Content-Length", "100000")
				_, _ = out.Write([]byte("PK"))
			})
		}, nil, "unexpected EOF"},
		{"another protocol", func(w *world, _ registrytest.Release) {
			r := w.release("1.1.0")
			r.Protocols = []string{"7.0"}
			w.server.Publish(r)
		}, nil, `speaks the version "7.0" of the protocol of the providers, and tofa only the versions 5 and 6. The newest one that does is 1.0.0`},
		{"another platform", func(w *world, _ registrytest.Release) {
			r := w.release("1.1.0")
			r.Platforms = []string{"plan9_mips"}
			w.server.Publish(r)
		}, nil, `only for "plan9_mips"`},
		{"unknown provider", func(w *world, _ registrytest.Release) {
			w.server.Handle("/v1/providers/org/test/versions", http.NotFound)
		}, nil, "has no such provider"},
		{"constraints that nothing fits", func(*world, registrytest.Release) {}, []string{"~> 1.0", ">= 2.0"}, "no version fits\n  main.hcl:1 asks for ~> 1.0\n  main.hcl:1 asks for >= 2.0\n  the newest version is 1.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			release := w.release("1.0.0")
			w.server.Publish(release)
			tt.change(w, release)
			constraints := tt.constraints
			if constraints == nil {
				constraints = []string{""}
			}
			_, err := w.install(nil, constraints...)
			w.wantError(err, tt.want)
			if files := w.installed(); len(files) > 0 {
				t.Errorf("got %v, want nothing in the cache", files)
			}
			if lock := w.lock(); lock != nil {
				t.Errorf("got %+v, want nothing locked", lock)
			}
		})
	}
}

func TestUnsigned(t *testing.T) {
	w := newWorld(t)
	release := w.release("1.0.0")
	release.Key = nil
	w.server.Publish(release)
	accept := func(i *registry.Installer) { i.Unsigned = []registry.Address{w.address} }
	if said := w.mustInstall(accept, ""); !strings.Contains(said, "NOT SIGNED") {
		t.Errorf("got %q", said)
	}
	if lock := w.lock(); !lock.Unsigned || lock.SignedBy != "" {
		t.Errorf("got %+v, want it to tell that nothing was signed", lock)
	}
	// The lock file is enough on another computer, for this version only.
	if err := os.RemoveAll(w.cache); err != nil {
		t.Fatal(err)
	}
	if said := w.mustInstall(nil, ""); !strings.Contains(said, "NOT SIGNED") {
		t.Errorf("got %q", said)
	}
	release.Version = "1.1.0"
	w.server.Publish(release)
	_, err := w.install(func(i *registry.Installer) { i.Upgrade = true }, "")
	w.wantError(err, "-allow-unsigned")

	other := registry.Address{Host: "example.com", Namespace: "a", Type: "b"}
	_, err = w.install(func(i *registry.Installer) { i.Unsigned = []registry.Address{other} }, "")
	w.wantError(err, "does not use example.com/a/b")
}

// TestLockedVersionThatChanged publishes a locked version again.
func TestLockedVersionThatChanged(t *testing.T) {
	w := newWorld(t)
	release := w.release("1.0.0")
	w.server.Publish(release)
	w.mustInstall(nil, "")
	if err := os.RemoveAll(w.cache); err != nil {
		t.Fatal(err)
	}
	release.Program = []byte("another program")
	w.server.Publish(release)
	for _, upgrade := range []bool{false, true} {
		_, err := w.install(func(i *registry.Installer) { i.Upgrade = upgrade }, "")
		w.wantError(err, "the version was changed since")
	}

	release.Key = nil
	w.server.Publish(release)
	_, err := w.install(func(i *registry.Installer) { i.Unsigned = []registry.Address{w.address} }, "")
	w.wantError(err, "says that it was signed by")
}

func TestUpgradeWithAnotherKey(t *testing.T) {
	w := newWorld(t)
	w.server.Publish(w.release("1.0.0"))
	w.mustInstall(nil, "")
	former := w.key.Fingerprint()
	w.key = registrytest.NewKey(t, 24*time.Hour, 0)
	w.server.Publish(w.release("1.1.0"))
	if said := w.mustInstall(func(i *registry.Installer) { i.Upgrade = true }, ""); !strings.Contains(said, "warning, 1.0.0 was signed by another key, "+former) {
		t.Errorf("got %q", said)
	}
}

// TestLockOfAnotherPlatform writes the lock file on another platform first.
func TestLockOfAnotherPlatform(t *testing.T) {
	w := newWorld(t)
	w.server.Publish(w.release("1.0.0"))
	w.mustInstall(func(i *registry.Installer) { i.Platform = registry.Platform{OS: "plan9", Arch: "mips"} }, "")
	there := w.lock()
	_, err := w.program("")
	w.wantError(err, "is not installed on this computer: run tofa init")

	w.server.Publish(w.release("1.1.0"))
	w.mustInstall(nil, "")
	if text, err := w.program(""); err != nil || text != "program 1.0.0" {
		t.Errorf("got %q and %v, want the version that is locked", text, err)
	}
	here := w.lock()
	for _, hash := range there.Hashes {
		if !here.Has(hash) {
			t.Errorf("the lock has lost %s", hash)
		}
	}
	if len(here.Hashes) != len(there.Hashes)+1 {
		t.Errorf("got %v, want the hash of the files of this platform too", here.Hashes)
	}
}

func TestChangedProgram(t *testing.T) {
	w := newWorld(t)
	w.server.Publish(w.release("1.0.0"))
	w.mustInstall(nil, "")
	index := slices.IndexFunc(w.installed(), func(path string) bool { return strings.Contains(filepath.Base(path), "terraform-provider-test") })
	path := w.installed()[index]
	for name, change := range map[string]func() error{
		"changed": func() error { return os.WriteFile(path, []byte("altered"), 0o600) },
		"with more files": func() error {
			return os.WriteFile(filepath.Join(filepath.Dir(path), "terraform-provider-test_other"), []byte("x"), 0o600)
		},
		"without its program": func() error { return os.Remove(path) },
	} {
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if _, err := w.program(""); err == nil || !strings.Contains(err.Error(), "it was changed") {
			t.Errorf("%s: got %v, want a refusal", name, err)
		}
		// It is installed again, from the same version.
		w.mustInstall(nil, "")
		if text, err := w.program(""); err != nil || text != "program 1.0.0" {
			t.Errorf("%s: got %q and %v", name, text, err)
		}
	}
}

// TestInstallAtOnce runs several commands on a configuration, and on others
// that share the cache.
func TestInstallAtOnce(t *testing.T) {
	w := newWorld(t)
	w.server.Publish(w.release("1.0.0"))
	dirs := []string{w.dir, w.dir, w.dir, t.TempDir(), t.TempDir(), t.TempDir()}
	errs := make([]error, len(dirs))
	var group sync.WaitGroup
	for i, dir := range dirs {
		group.Go(func() {
			installer := &registry.Installer{Cache: w.cache, Platform: registry.ThisPlatform, Transport: w.server.Transport(), Say: func(string) {}}
			errs[i] = installIn(t.Context(), dir, installer, []registry.Requirement{{Address: w.address}})
		})
	}
	group.Wait()
	for i, dir := range dirs {
		if errs[i] != nil {
			t.Errorf("got %v", errs[i])
		}
		w.dir = dir
		if text, err := w.program(""); err != nil || text != "program 1.0.0" {
			t.Errorf("got %q and %v", text, err)
		}
	}
	if files := w.installed(); len(files) != 2 {
		t.Errorf("got %v, want the two files of the provider", files)
	}
}

// TestCancelledInstall ends a command in the middle of a download, and starts
// again after another one was killed.
func TestCancelledInstall(t *testing.T) {
	w := newWorld(t)
	release := w.release("1.0.0")
	w.server.Publish(release)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.server.Handle(release.Path(registry.ThisPlatform.String()), func(out http.ResponseWriter, in *http.Request) {
		_, _ = out.Write([]byte("PK"))
		_ = http.NewResponseController(out).Flush()
		cancel()
		<-in.Context().Done()
	})
	installer := &registry.Installer{Cache: w.cache, Platform: registry.ThisPlatform, Transport: w.server.Transport(), Say: func(string) {}}
	w.wantError(installIn(ctx, w.dir, installer, []registry.Requirement{{Address: w.address}}), "context canceled")
	if files := w.installed(); len(files) > 0 {
		t.Errorf("got %v, want nothing in the cache", files)
	}

	left := filepath.Join(w.cache, w.address.String(), "1.0.0", ".tmp-1", "package")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	w.server.Publish(release)
	w.mustInstall(nil, "")
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Errorf("got %v, want what was left to be removed", err)
	}
}

// TestInstallForMachines installs a provider for this computer and for the machine
// that it runs on.
func TestInstallForMachines(t *testing.T) {
	w := newWorld(t)
	w.server.Publish(w.release("1.0.0"))
	w.server.Publish(w.release("1.1.0"))
	plan9, err := registry.ParsePlatform("plan9_mips")
	if err != nil {
		t.Fatal(err)
	}
	forMachines := func(i *registry.Installer) { i.Machines = []registry.Platform{registry.ThisPlatform, plan9} }
	onMachine := func() (string, error) {
		path, err := registry.NewInstalled(w.dir).ProgramFor(w.address, registry.Constraint{}, plan9)
		if err != nil {
			return "", err
		}
		text, err := os.ReadFile(path)
		return string(text), err
	}

	// A provider that only runs here needs nothing more.
	w.mustInstall(forMachines, "1.0.0")
	if files := w.installed(); len(files) != 2 {
		t.Errorf("got %q, want one program", files)
	}
	_, err = onMachine()
	w.wantError(err, "/org/test 1.0.0 is not installed for plan9_mips: run tofa init -platform=plan9_mips")

	w.onMachine = true
	said := w.mustInstall(forMachines, "1.0.0")
	if !strings.Contains(said, "1.0.0: already installed\n") || !strings.Contains(said, "1.0.0 for plan9_mips: installed, signed by ") {
		t.Errorf("got %q", said)
	}
	if text, err := onMachine(); err != nil || text != "program 1.0.0" {
		t.Errorf("got %q and %v", text, err)
	}
	if hashes := w.lock().Hashes; len(hashes) != 4 {
		t.Errorf("got %q, want the hashes of the files for both", hashes)
	}

	// The version is chosen once.
	said = w.mustInstall(func(i *registry.Installer) {
		forMachines(i)
		i.Upgrade = true
	}, "")
	if text, err := onMachine(); err != nil || text != "program 1.1.0" || strings.Count(said, "1.1.0") != 4 {
		t.Errorf("got %q and %v: %s", text, err, said)
	}

	// What is sent to the machine is checked as what runs here.
	for _, path := range w.installed() {
		if strings.Contains(path, "plan9_mips") && strings.HasSuffix(path, "_v1.1.0") {
			if err := os.WriteFile(path, []byte("altered"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, err = onMachine()
	w.wantError(err, "it was changed")
	w.wantError(err, "Run tofa init -platform=plan9_mips, which checks it again")
	if _, err := w.program(""); err != nil {
		t.Error(err)
	}
}

func TestParsePlatform(t *testing.T) {
	if got, err := registry.ParsePlatform("linux_arm64"); err != nil || got.String() != "linux_arm64" {
		t.Errorf("got %v and %v", got, err)
	}
	for _, text := range []string{"", "linux", "linux_", "_arm64", "../x_y", "linux_arm64/..", "linux_x86_64", "Linux_arm64"} {
		if got, err := registry.ParsePlatform(text); err == nil {
			t.Errorf("%q: got %v, want an error", text, got)
		}
	}
}
