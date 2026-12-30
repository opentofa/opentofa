// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package registrytest is a registry of providers for the tests, on this
// computer, with keys made by the test.
package registrytest

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// Key signs the files of a publisher.
type Key struct {
	t      *testing.T
	Entity *openpgp.Entity
	made   time.Time
}

// NewKey returns a key made some time ago, which expires after its life, or
// never when it is zero.
func NewKey(t *testing.T, ago, life time.Duration) *Key {
	t.Helper()
	made := time.Now().Add(-ago).Truncate(time.Second)
	entity, err := openpgp.NewEntity("Publisher", "", "publisher@example.org", &packet.Config{
		Algorithm: packet.PubKeyAlgoEdDSA, KeyLifetimeSecs: uint32(life / time.Second), Time: func() time.Time { return made },
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Key{t: t, Entity: entity, made: made}
}

// Text returns the public key.
func (k *Key) Text() string {
	k.t.Helper()
	var text bytes.Buffer
	writer, err := armor.Encode(&text, openpgp.PublicKeyType, nil)
	if err != nil {
		k.t.Fatal(err)
	}
	if err := k.Entity.Serialize(writer); err != nil {
		k.t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		k.t.Fatal(err)
	}
	return text.String()
}

// Fingerprint returns the fingerprint of the key, as the lock file has it.
func (k *Key) Fingerprint() string { return fmt.Sprintf("%X", k.Entity.PrimaryKey.Fingerprint) }

// Sign returns the detached signature of a file, made some time after the key.
func (k *Key) Sign(file []byte, after time.Duration) []byte {
	k.t.Helper()
	var signature bytes.Buffer
	// The library refuses to sign with a key that has expired: the time is only
	// changed in the signature.
	signer := *k.Entity.PrivateKey
	made := &packet.Signature{
		Version: signer.Version, SigType: packet.SigTypeBinary, PubKeyAlgo: signer.PubKeyAlgo, Hash: (&packet.Config{}).Hash(),
		CreationTime: k.made.Add(after), IssuerKeyId: &signer.KeyId, IssuerFingerprint: signer.Fingerprint,
	}
	hash, err := made.PrepareSign(nil)
	if err != nil {
		k.t.Fatal(err)
	}
	_, _ = hash.Write(file)
	if err := made.Sign(hash, &signer, nil); err != nil {
		k.t.Fatal(err)
	}
	if err := made.Serialize(&signature); err != nil {
		k.t.Fatal(err)
	}
	return signature.Bytes()
}

// Release is a version of a provider.
type Release struct {
	// Name is the namespace and the type of the provider.
	Name, Version string
	Protocols     []string
	// Platforms are such as linux_amd64.
	Platforms []string
	// Start is the name of the program in a release of GitHub, terraform-provider-NAME when
	// it is empty.
	Start string
	// Program is the content of the program.
	Program []byte
	// Key signs the sums. There is no key when it is nil.
	Key *Key
}

// Server is a registry that speaks HTTPS. A test changes what it answers.
type Server struct {
	t      *testing.T
	server *httptest.Server
	mutex  sync.Mutex
	pages  map[string]http.HandlerFunc
	asked  []string
	list   map[string][]any
	// credentials tells that a request had one.
	credentials bool
}

// NewServer returns a registry without any provider.
func NewServer(t *testing.T) *Server {
	t.Helper()
	s := &Server{t: t, pages: map[string]http.HandlerFunc{}, list: map[string][]any{}}
	s.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mutex.Lock()
		s.asked = append(s.asked, r.URL.Path)
		s.credentials = s.credentials || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != ""
		page, ok := s.pages[r.URL.Path]
		s.mutex.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		page(w, r)
	}))
	t.Cleanup(s.server.Close)
	s.JSON("/.well-known/terraform.json", map[string]string{"providers.v1": "/v1/providers/"})
	return s
}

// Host returns the host of the registry, for the addresses of its providers.
func (s *Server) Host() string { return s.server.Listener.Addr().String() }

// Transport returns what trusts the certificate of the registry.
func (s *Server) Transport() http.RoundTripper { return s.server.Client().Transport }

// Certificate returns the certificate of the registry.
func (s *Server) Certificate() []byte { return s.server.Certificate().Raw }

// Asked returns the paths that were asked for, and forgets them.
func (s *Server) Asked() []string {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	asked := s.asked
	s.asked = nil
	return asked
}

// Handle answers a path with a function.
func (s *Server) Handle(path string, page http.HandlerFunc) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.pages[path] = page
}

// Bytes answers a path with a content.
func (s *Server) Bytes(path string, content []byte) {
	s.Handle(path, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(content) })
}

// JSON answers a path with a document.
func (s *Server) JSON(path string, document any) {
	s.t.Helper()
	text, err := json.Marshal(document)
	if err != nil {
		s.t.Fatal(err)
	}
	s.Bytes(path, text)
}

// Path returns where a file of a release is. The files are the archives, by
// platform, SHA256SUMS and SHA256SUMS.sig.
func (r Release) Path(file string) string {
	if strings.HasPrefix(file, "SHA256SUMS") {
		return "/files/" + r.Name + "/" + r.start() + file
	}
	return "/files/" + r.Name + "/" + r.start() + file + ".zip"
}

func (r Release) start() string {
	_, name, _ := strings.Cut(r.Name, "/")
	return "terraform-provider-" + name + "_" + r.Version + "_"
}

// Publish adds a version, with a good signature.
func (s *Server) Publish(r Release) {
	s.t.Helper()
	if r.Protocols == nil {
		r.Protocols = []string{"5.0"}
	}
	var sums strings.Builder
	var platforms []any
	base := "/v1/providers/" + r.Name + "/"
	for _, platform := range r.Platforms {
		system, processor, _ := strings.Cut(platform, "_")
		platforms = append(platforms, map[string]string{"os": system, "arch": processor})
		// Each platform has its own program.
		archive := Archive(s.t, map[string]string{
			strings.TrimSuffix(r.start(), "_"+r.Version+"_") + "_v" + r.Version: string(r.Program),
			"README.md": "For " + platform + "\n",
		})
		s.Bytes(r.Path(platform), archive)
		sum := fmt.Sprintf("%x", sha256.Sum256(archive))
		fmt.Fprintf(&sums, "%s  %s%s.zip\n", sum, r.start(), platform)
		var keys []any
		if r.Key != nil {
			keys = []any{map[string]string{"ascii_armor": r.Key.Text()}}
		}
		s.JSON(base+r.Version+"/download/"+system+"/"+processor, map[string]any{
			"protocols": r.Protocols, "filename": r.start() + platform + ".zip", "shasum": sum,
			"download_url": r.Path(platform), "shasums_url": r.Path("SHA256SUMS"), "shasums_signature_url": r.Path("SHA256SUMS.sig"),
			"signing_keys": map[string]any{"gpg_public_keys": keys},
		})
	}
	s.Bytes(r.Path("SHA256SUMS"), []byte(sums.String()))
	if r.Key != nil {
		s.Bytes(r.Path("SHA256SUMS.sig"), r.Key.Sign([]byte(sums.String()), time.Second))
	}
	s.list[r.Name] = append(s.list[r.Name], map[string]any{"version": r.Version, "protocols": r.Protocols, "platforms": platforms})
	s.JSON(base+"versions", map[string]any{"versions": s.list[r.Name]})
}

// Archive returns an archive with files, by name.
func Archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var content bytes.Buffer
	writer := zip.NewWriter(&content)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		file, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}
