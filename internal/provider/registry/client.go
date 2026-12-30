// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/opentofa/opentofa/internal/logging"
)

// What a registry may send at most, and for how long.
const (
	maxDocument     = 16 << 20
	maxArchive      = 1 << 30
	documentTimeout = time.Minute
	archiveTimeout  = 30 * time.Minute
	// idleTimeout is how long nothing may come.
	idleTimeout = 30 * time.Second
)

// errNotFound reports what the registry does not have.
var errNotFound = errors.New("not found")

// Platform is a system and a processor, with the names of Go.
type Platform struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

func (p Platform) String() string { return p.OS + "_" + p.Arch }

// ParsePlatform reads a platform such as linux_arm64. It has nothing that would
// change a path.
func ParsePlatform(text string) (Platform, error) {
	system, processor, ok := strings.Cut(text, "_")
	odd := func(one rune) bool { return (one < 'a' || one > 'z') && (one < '0' || one > '9') }
	if !ok || system == "" || processor == "" || strings.ContainsFunc(system+processor, odd) {
		return Platform{}, fmt.Errorf("%q is not a platform such as linux_arm64", text)
	}
	return Platform{OS: system, Arch: processor}, nil
}

// Version is a version that a registry has.
type Version struct {
	Version string `json:"version"`
	// Protocols and Platforms may be empty: the registry does not tell.
	Protocols []string   `json:"protocols"`
	Platforms []Platform `json:"platforms"`
}

// Release tells where the files of a version are, for one platform.
type Release struct {
	Protocols    []string `json:"protocols"`
	Filename     string   `json:"filename"`
	ArchiveURL   string   `json:"download_url"`
	SumsURL      string   `json:"shasums_url"`
	SignatureURL string   `json:"shasums_signature_url"`
	SigningKeys  struct {
		GPG []struct {
			Text string `json:"ascii_armor"`
		} `json:"gpg_public_keys"`
	} `json:"signing_keys"`

	// base is where the document was: the addresses may start from it.
	base *url.URL
	// host is the one of the registry that has it.
	host string
	// program is the name of the program, which starts the names of the files.
	program string
	// others are where the release may be instead, under other names.
	others []*Release
}

// Keys returns the keys of the publisher, in their text form.
func (r *Release) Keys() []string {
	var keys []string
	for _, key := range r.SigningKeys.GPG {
		keys = append(keys, key.Text)
	}
	return keys
}

// Client asks the registries. It only speaks HTTPS, also when it is sent
// elsewhere.
type Client struct {
	http *http.Client
	idle time.Duration
	// services holds where the providers are, by host.
	services map[string]*url.URL
}

// NewClient returns a client that uses a transport, or the usual one when it is
// nil. The tokens are for the registries that need one.
func NewClient(transport http.RoundTripper, tokens Tokens) *Client {
	if transport == nil {
		usual := http.DefaultTransport.(*http.Transport).Clone()
		usual.ResponseHeaderTimeout = idleTimeout
		transport = usual
	}
	return &Client{http: &http.Client{Transport: onlyHTTPS{authorized{transport, tokens}}}, idle: idleTimeout, services: map[string]*url.URL{}}
}

// onlyHTTPS refuses any other protocol. The redirections go through it too.
type onlyHTTPS struct{ next http.RoundTripper }

func (o onlyHTTPS) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Scheme != "https" {
		return nil, errors.New("only https is allowed")
	}
	return o.next.RoundTrip(request)
}

// Versions returns the versions of a provider.
func (c *Client) Versions(ctx context.Context, address Address) ([]Version, error) {
	if address.Repository != "" {
		return c.releases(ctx, address)
	}
	ctx = onBehalfOf(ctx, address.Host)
	service, err := c.service(ctx, address.Host)
	if err != nil {
		return nil, err
	}
	var list struct {
		Versions []Version `json:"versions"`
	}
	_, err = c.document(ctx, service.JoinPath(address.Namespace, address.Type, "versions"), &list)
	if errors.Is(err, errNotFound) {
		return nil, fmt.Errorf("the registry %s has no such provider", address.Host)
	}
	return list.Versions, err
}

// Release returns where the files of a version are.
func (c *Client) Release(ctx context.Context, address Address, version string, platform Platform) (*Release, error) {
	if address.Repository != "" {
		return releaseOf(address, version, platform), nil
	}
	ctx = onBehalfOf(ctx, address.Host)
	service, err := c.service(ctx, address.Host)
	if err != nil {
		return nil, err
	}
	release := &Release{host: address.Host, program: address.programs()[0]}
	release.base, err = c.document(ctx, service.JoinPath(address.Namespace, address.Type, version, "download", platform.OS, platform.Arch), release)
	if errors.Is(err, errNotFound) {
		return nil, fmt.Errorf("the registry %s does not have the version %s for %s", address.Host, version, platform)
	}
	return release, err
}

// service returns where a host has its providers.
func (c *Client) service(ctx context.Context, host string) (*url.URL, error) {
	if service, ok := c.services[host]; ok {
		return service, nil
	}
	var services map[string]any
	base, err := c.document(ctx, &url.URL{Scheme: "https", Host: host, Path: "/.well-known/terraform.json"}, &services)
	if errors.Is(err, errNotFound) {
		return nil, fmt.Errorf("%s is not a registry: it has no /.well-known/terraform.json", host)
	}
	if err != nil {
		return nil, err
	}
	text, ok := services["providers.v1"].(string)
	if !ok {
		return nil, fmt.Errorf("the registry %s has no providers", host)
	}
	service, err := base.Parse(text)
	if err != nil {
		return nil, err
	}
	c.services[host] = service
	return service, nil
}

// document reads a JSON document, and returns where it was in the end.
func (c *Client) document(ctx context.Context, from *url.URL, to any) (*url.URL, error) {
	var text bytes.Buffer
	at, err := c.get(ctx, from, &text, maxDocument, documentTimeout)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(text.Bytes(), to); err != nil {
		return nil, fmt.Errorf("%s: %w", from, err)
	}
	return at, nil
}

// File reads a small file of a release.
func (c *Client) File(ctx context.Context, release *Release, reference string) ([]byte, error) {
	from, err := release.base.Parse(reference)
	if err != nil {
		return nil, err
	}
	var text bytes.Buffer
	_, err = c.get(onBehalfOf(ctx, release.host), from, &text, maxDocument, documentTimeout)
	return text.Bytes(), err
}

// Sums returns the sums of a release. The first ones that are found tell which one it is.
func (c *Client) Sums(ctx context.Context, release *Release) ([]byte, error) {
	text, err := c.File(ctx, release, release.SumsURL)
	for _, other := range release.others {
		if !errors.Is(err, errNotFound) {
			break
		}
		if text, err = c.File(ctx, other, other.SumsURL); err == nil {
			*release = *other
		}
	}
	return text, err
}

// Archive writes the archive of a release.
func (c *Client) Archive(ctx context.Context, release *Release, to io.Writer) error {
	from, err := release.base.Parse(release.ArchiveURL)
	if err != nil {
		return err
	}
	_, err = c.get(onBehalfOf(ctx, release.host), from, to, maxArchive, archiveTimeout)
	return err
}

// get writes what is at an address, and returns the last one it was sent to.
func (c *Client) get(ctx context.Context, from *url.URL, to io.Writer, most int64, timeout time.Duration) (_ *url.URL, err error) {
	start, code, written := time.Now(), 0, int64(0)
	defer func() {
		logging.Debug("download", "address", withoutQuery(from), "status", code, "bytes", written, logging.Failure(err), logging.Since(start))
	}()
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, fmt.Errorf("it took more than %s", timeout))
	defer cancel()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	defer func() {
		if err != nil && !errors.Is(err, errNotFound) {
			if cause := context.Cause(ctx); cause != nil {
				err = cause
			}
			err = fmt.Errorf("%s: %w", withoutQuery(from), withoutAddress(err))
		}
	}()
	idle := time.AfterFunc(c.idle, func() { stop(fmt.Errorf("nothing came for %s", c.idle)) })
	defer idle.Stop()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, from.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	code = response.StatusCode
	if at := withoutQuery(response.Request.URL); at != withoutQuery(from) {
		logging.Debug("download sent elsewhere", "address", withoutQuery(from), "to", at)
	}
	switch {
	case response.StatusCode == http.StatusNotFound:
		return nil, errNotFound
	case response.StatusCode == http.StatusUnauthorized && response.Request.URL.Host == ctx.Value(registryKey{}):
		return nil, fmt.Errorf("the registry wants a token, or another one than what it got: run tofa login %s", response.Request.URL.Host)
	case (response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusTooManyRequests) && response.Header.Get("X-RateLimit-Remaining") == "0":
		return nil, tooMany(response.Header.Get("X-RateLimit-Reset"))
	case response.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("the server answered %d %s", response.StatusCode, http.StatusText(response.StatusCode))
	}
	written, err = io.Copy(to, &lively{from: io.LimitReader(response.Body, most+1), idle: idle, limit: c.idle})
	if err == nil && written > most {
		err = fmt.Errorf("the answer has more than %d MiB", most>>20)
	}
	if err == nil {
		// An interrupted answer may look like one that ended.
		err = ctx.Err()
	}
	return response.Request.URL, err
}

// withoutQuery returns an address to show. Its query may hold a temporary access.
func withoutQuery(address *url.URL) string {
	shown := url.URL{Scheme: address.Scheme, Host: address.Host, Path: address.Path}
	return shown.String()
}

// withoutAddress removes the address that an error of the client starts with.
func withoutAddress(err error) error {
	var failed *url.Error
	if errors.As(err, &failed) {
		return failed.Err
	}
	return err
}

// lively puts off the end of a request each time that something comes.
type lively struct {
	from  io.Reader
	idle  *time.Timer
	limit time.Duration
}

func (l *lively) Read(data []byte) (int, error) {
	n, err := l.from.Read(data)
	if n > 0 {
		l.idle.Reset(l.limit)
	}
	return n, err
}
