// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Tokens holds the tokens of the registries, by host.
type Tokens map[string]string

// String hides the tokens from what shows them by mistake.
func (t Tokens) String() string { return fmt.Sprintf("%d hidden tokens", len(t)) }

// GoString does the same.
func (t Tokens) GoString() string { return t.String() }

// credentials is the form of the file, the one that OpenTofu has too.
type credentials struct {
	Hosts map[string]hostCredentials `json:"credentials"`
}

type hostCredentials struct {
	Token string `json:"token"`
}

// ParseHost reads the name of the host of a registry.
func ParseHost(text string) (string, error) {
	address, err := ParseAddress(text + "/any/any")
	if err != nil || strings.Contains(text, "/") {
		return "", fmt.Errorf("%q is not the host of a registry, such as registry.example.org", text)
	}
	return address.Host, nil
}

// ReadTokens reads the tokens of a file. There is none without the file, which only its
// user may read.
func ReadTokens(path string) (Tokens, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Tokens{}, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("other users can access %s, which has tokens: run chmod 600 on it, and change the tokens", path)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var saved credentials
	if json.Unmarshal(text, &saved) != nil {
		// The error could show a part of a token.
		return nil, fmt.Errorf("%s is not a file of tokens", path)
	}
	tokens := Tokens{}
	for host, one := range saved.Hosts {
		tokens[host] = one.Token
	}
	return tokens, nil
}

// SaveToken keeps the token of a host in a file.
func SaveToken(ctx context.Context, path, host, token string) error {
	if token == "" || strings.ContainsFunc(token, func(r rune) bool { return r > unicode.MaxASCII || !unicode.IsGraphic(r) || r == ' ' }) {
		return errors.New("this is not a token: it is empty, or has a space or a character that a token cannot have")
	}
	return changeTokens(ctx, path, func(tokens Tokens) error {
		tokens[host] = token
		return nil
	})
}

// ErrNoToken reports a host that has no token.
var ErrNoToken = errors.New("there is no token for it")

// RemoveToken removes the token of a host from a file.
func RemoveToken(ctx context.Context, path, host string) error {
	return changeTokens(ctx, path, func(tokens Tokens) error {
		if _, ok := tokens[host]; !ok {
			return ErrNoToken
		}
		delete(tokens, host)
		return nil
	})
}

func changeTokens(ctx context.Context, path string, change func(Tokens) error) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	unlock, err := LockDir(ctx, dir)
	if err != nil {
		return err
	}
	defer unlock()
	tokens, err := ReadTokens(path)
	if err != nil {
		return err
	}
	if err := change(tokens); err != nil {
		return err
	}
	saved := credentials{Hosts: map[string]hostCredentials{}}
	for host, token := range tokens {
		saved.Hosts[host] = hostCredentials{token}
	}
	text, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	// The file is created for its user only, then takes the place of the former one.
	file, err := os.CreateTemp(dir, ".credentials-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(file.Name())
		}
	}()
	_, err = file.Write(append(text, '\n'))
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

type registryKey struct{}

// onBehalfOf tells which registry the requests are made for.
func onBehalfOf(ctx context.Context, host string) context.Context {
	return context.WithValue(ctx, registryKey{}, host)
}

// authorized gives its token to a registry: only for a request that is made for it, and
// that goes to its own host. Each redirection comes here too, without the token of the
// former request.
type authorized struct {
	next   http.RoundTripper
	tokens Tokens
}

func (a authorized) RoundTrip(request *http.Request) (*http.Response, error) {
	host, _ := request.Context().Value(registryKey{}).(string)
	if token := a.tokens[host]; token != "" && request.URL.Host == host && request.URL.Scheme == "https" {
		request = request.Clone(request.Context())
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return a.next.RoundTrip(request)
}
