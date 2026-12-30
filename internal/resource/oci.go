// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// ociScheme starts the address of a repository of an OCI registry, such as
// oci://ghcr.io/owner/name. The sum of the file names it there: there is no tag.
const ociScheme = "oci://"

// maxRedirects is how many addresses a registry can lead to, one after the other.
const maxRedirects = 5

var (
	validBlobName  = regexp.MustCompile(`^[a-z0-9]+(?:(?:\.|_|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:\.|_|__|-+)[a-z0-9]+)*)*$`)
	validRegistry  = regexp.MustCompile(`^(?:[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?|\[::1\])(?::[0-9]{1,5})?$`)
	validToken     = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]+$`)
	challengeValue = regexp.MustCompile(`([A-Za-z_]+)="([^"]*)"`)
)

// checkRepository tells what is wrong with the address of a repository.
func checkRepository(address string) string {
	registry, name, _ := strings.Cut(strings.TrimPrefix(address, ociScheme), "/")
	if !validRegistry.MatchString(registry) || !validBlobName.MatchString(name) {
		return "The address of a file in an OCI registry is oci://HOST/NAME, such as oci://ghcr.io/owner/name, without a tag: sha256 names the file."
	}
	return ""
}

// blob is a file of a repository of an OCI registry.
type blob struct {
	registry, name, sum string
}

func (b blob) String() string { return ociScheme + b.registry + "/" + b.name }

// isLoopback tells whether an address, with or without a port, is this machine.
func isLoopback(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

// fetchBlob writes a file of an OCI registry in a file, with the curl of the
// machine. No credential is used: a registry that asks for a token gives one to
// anybody, for what is public.
func fetchBlob(address, sum string, file *os.File) error {
	registry, name, _ := strings.Cut(strings.TrimPrefix(address, ociScheme), "/")
	b := blob{registry: registry, name: name, sum: sum}
	scheme := "https"
	if isLoopback(registry) {
		scheme = "http"
	}
	at := &url.URL{Scheme: scheme, Host: registry, Path: "/v2/" + name + "/blobs/sha256:" + sum}
	token := ""
	for redirects := 0; ; {
		given := ""
		// The token is for the registry, not for the storage that it leads to.
		if at.Scheme == scheme && at.Host == registry {
			given = token
		}
		answer, err := b.get(at, given, file)
		if err != nil {
			return err
		}
		switch {
		case answer.status == 200:
			return nil
		case answer.status == 401 && token == "" && at.Host == registry:
			if token, err = b.token(answer.challenge); err != nil {
				return err
			}
		case answer.status == 401 || answer.status == 403:
			return fmt.Errorf("%s: %s refuses an anonymous access (%d): only what is public can be downloaded", b, at.Host, answer.status)
		case answer.status == 404:
			return fmt.Errorf("%s has no file whose SHA-256 is %s", b, sum)
		case answer.status >= 300 && answer.status < 400 && answer.location != "":
			if redirects++; redirects > maxRedirects {
				return fmt.Errorf("%s: the registry leads to too many addresses", b)
			}
			if at, err = b.follow(answer.location); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: %s answered %d", b, at.Host, answer.status)
		}
	}
}

// follow checks an address that the registry gives. It may hold a secret: no error
// shows it.
func (b blob) follow(address string) (*url.URL, error) {
	to, err := url.Parse(address)
	if err != nil || to.Host == "" || to.User != nil {
		return nil, fmt.Errorf("%s: the registry gives an address that cannot be used", b)
	}
	if to.Scheme != "https" && (to.Scheme != "http" || !isLoopback(b.registry) || !isLoopback(to.Host)) {
		return nil, fmt.Errorf("%s: the registry leads to %s, which is not reached over https", b, to.Host)
	}
	return to, nil
}

// token asks for an anonymous token, where the registry tells to.
func (b blob) token(challenge string) (string, error) {
	kind, rest, _ := strings.Cut(challenge, " ")
	if !strings.EqualFold(kind, "Bearer") {
		return "", fmt.Errorf("%s: the registry asks for a password: only what is public can be downloaded", b)
	}
	values := map[string]string{}
	for _, one := range challengeValue.FindAllStringSubmatch(rest, -1) {
		values[strings.ToLower(one[1])] = one[2]
	}
	realm, err := b.follow(values["realm"])
	if err != nil {
		return "", err
	}
	query := realm.Query()
	if values["service"] != "" {
		query.Set("service", values["service"])
	}
	// Whatever the registry asks for, reading is enough.
	query.Set("scope", "repository:"+b.name+":pull")
	realm.RawQuery = query.Encode()
	answer, err := b.get(realm, "", nil)
	if err != nil {
		return "", err
	}
	if answer.status != 200 {
		return "", fmt.Errorf("%s: %s gives no anonymous token (%d): only what is public can be downloaded", b, realm.Host, answer.status)
	}
	given := struct {
		Token  string `json:"token"`
		Access string `json:"access_token"`
	}{}
	if json.Unmarshal([]byte(answer.body), &given) != nil || !validToken.MatchString(cmp.Or(given.Token, given.Access)) {
		return "", fmt.Errorf("%s: %s gives no token that can be used", b, realm.Host)
	}
	return cmp.Or(given.Token, given.Access), nil
}

// answer is what a server answers to one request.
type answer struct {
	status int
	// location is where a redirect leads, and challenge how to get a token.
	location, challenge string
	// body is only there when it goes to no file.
	body string
}

// get makes one request and follows no redirect. The body goes to a file, or to the
// answer without one. Curl reads what it must do on its input: its arguments
// can be seen by all the users of the machine.
func (b blob) get(from *url.URL, token string, file *os.File) (answer, error) {
	const mark = "\ntofa-answer "
	lines := []string{
		"silent", "show-error", "globoff", "connect-timeout = 20", "retry = 3",
		"url = " + quoted(from.String()),
		"write-out = " + quoted(mark+"%{http_code} %{redirect_url}\n"),
	}
	if from.Scheme == "https" {
		lines = append(lines, "proto = \"=https\"")
	}
	if token != "" {
		lines = append(lines, "header = "+quoted("Authorization: Bearer "+token))
	}
	if file == nil {
		lines = append(lines, "max-filesize = 1048576")
	} else {
		// An answer without a body would leave the one before.
		if err := file.Truncate(0); err != nil {
			return answer{}, err
		}
		lines = append(lines, "output = "+quoted(intoFile), `dump-header = "-"`)
	}
	// Without --disable, which comes first, it could read a password in its own
	// configuration.
	input := strings.NewReader(strings.Join(lines, "\n") + "\n")
	var out string
	var err error
	if arguments := []string{"--disable", "--config", "-"}; file == nil {
		out, err = outputFrom(input, "/", "curl", arguments...)
	} else {
		out, err = outputInto(file, input, "curl", arguments...)
	}
	if errors.Is(err, exec.ErrNotFound) {
		return answer{}, fmt.Errorf("%s: this machine has no curl, which a download from an OCI registry needs: wget would show the token of the registry, or give it to another server", b)
	}
	if err != nil {
		return answer{}, fmt.Errorf("%s: %s: %w", b, from.Host, err)
	}
	i := strings.LastIndex(out, mark)
	if i < 0 {
		return answer{}, fmt.Errorf("%s: curl does not tell what %s answered", b, from.Host)
	}
	status, location, _ := strings.Cut(strings.TrimSuffix(out[i+len(mark):], "\n"), " ")
	got := answer{location: location, body: out[:i]}
	if got.status, err = strconv.Atoi(status); err != nil {
		return answer{}, fmt.Errorf("%s: curl does not tell what %s answered", b, from.Host)
	}
	if file != nil {
		got.challenge, got.body = challengeIn(got.body), ""
	}
	return got, nil
}

// quoted writes a value for the configuration of curl.
func quoted(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(value) + `"`
}

// challengeIn returns how to get a token, as the headers of the last answer tell. A
// proxy, or a request made again, has its own headers before.
func challengeIn(headers string) string {
	found := ""
	for line := range strings.Lines(headers) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), ":")
		switch {
		case strings.HasPrefix(line, "HTTP/"):
			found = ""
		case strings.EqualFold(name, "WWW-Authenticate") && (found == "" || strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "bearer ")):
			found = strings.TrimSpace(value)
		}
	}
	return found
}
