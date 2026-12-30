// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/opentofa/opentofa/internal/provider/registry"
)

// login keeps the token of a registry, which comes from the terminal or from the
// standard input. It is never an argument: other programs can see those.
func login(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	host, path, code, ok := registryHost("login", args, stderr)
	if !ok {
		return code
	}
	// It fails before anything is typed.
	if _, err := registry.ReadTokens(path); err != nil {
		return failure(stderr, err)
	}
	token, err := readToken(host, stdin, stderr)
	if err == nil {
		err = registry.SaveToken(context.Background(), path, host, token)
	}
	if err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, "The token of "+host+" is in "+path+", in clear and for you only. It was not tried.\n")
}

func readToken(host string, stdin io.Reader, stderr io.Writer) (token string, err error) {
	read := func() error {
		token, err = bufio.NewReader(io.LimitReader(stdin, 64<<10)).ReadString('\n')
		token = strings.TrimSpace(token)
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if !isTerminal(stdin) {
		return token, read()
	}
	if viewOf(stderr).asksNothing {
		return "", errors.New("nothing is asked with -input=false: give the token on the standard input")
	}
	_ = printTo(stderr, "Token for "+host+", which is not shown: ")
	err = withoutEcho(stdin.(*os.File), read)
	_ = printTo(stderr, "\n")
	return token, err
}

// logout forgets the token of a registry, which stays valid there.
func logout(args []string, stdout, stderr io.Writer) int {
	host, path, code, ok := registryHost("logout", args, stderr)
	if !ok {
		return code
	}
	err := registry.RemoveToken(context.Background(), path, host)
	if errors.Is(err, registry.ErrNoToken) {
		return printTo(stdout, host+": "+err.Error()+".\n")
	}
	if err != nil {
		return failure(stderr, fmt.Errorf("%s: %w", host, err))
	}
	return printTo(stdout, "The token of "+host+" is no longer in "+path+". It is still valid: revoke it on the registry.\n")
}

// registryHost parses the arguments of login and logout, and returns the file of the
// tokens.
func registryHost(command string, args []string, stderr io.Writer) (host, path string, code int, ok bool) {
	flags := newFlags(command)
	if code, ok := parse(flags, args, stderr); !ok {
		return "", "", code, false
	}
	if flags.NArg() != 1 {
		return "", "", usageError(stderr, command+" needs the host of a registry, and nothing else"), false
	}
	host, err := registry.ParseHost(flags.Arg(0))
	if err != nil {
		// It may be a token that was given in the wrong place.
		return "", "", usageError(stderr, "this is not the host of a registry, such as registry.example.org"), false
	}
	if path, err = credentialsFile(); err != nil {
		return "", "", failure(stderr, err), false
	}
	return host, path, ExitOK, true
}

// credentialsFile returns the path of the file of the tokens of the registries.
func credentialsFile() (string, error) {
	if path := os.Getenv("TOFA_CREDENTIALS_FILE"); path != "" {
		return path, nil
	}
	home, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "tofa", "credentials.json"), nil
}

// registryTokens returns the tokens that the user gave.
func registryTokens() (registry.Tokens, error) {
	path, err := credentialsFile()
	if err != nil {
		return nil, err
	}
	return registry.ReadTokens(path)
}
