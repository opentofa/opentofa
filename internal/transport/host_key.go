// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"syscall"

	"github.com/opentofa/opentofa/internal/logging"
)

// keyMark starts the line that tells which key a server shows when it is not an
// expected one.
const keyMark = "tofa-host-key"

// keyScript is what ssh runs to know the keys of a server. It is given the
// fingerprint, the type and the text of the one that the server shows, then the
// expected fingerprints, and writes this key as a known one when it has one of them.
// It is first called before there is a key. It has no single quote, no percent sign
// and no backslash.
const keyScript = `shown=$1 type=$2 key=$3; shift 3; ` +
	`for one do [ "$one" = "$shown" ] && { echo "* $type $key"; exit 0; }; done; ` +
	`[ "$shown" = NONE ] || echo "` + keyMark + ` $type $shown" >&2`

var (
	shownKey    = regexp.MustCompile(keyMark + ` (\S+) (SHA256:[A-Za-z0-9+/]{43})`)
	fingerprint = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)
	certificate = regexp.MustCompile(`-cert(-v[0-9]+)?(@|$)`)
)

// IsFingerprint tells whether a text is the fingerprint of a key, as ssh-keygen -l
// writes it.
func IsFingerprint(text string) bool { return fingerprint.MatchString(text) }

// JoinKeys returns fingerprints as a host has them.
func JoinKeys(fingerprints []string) string { return strings.Join(fingerprints, " ") }

// keyOptions returns the options that have ssh only accept the expected keys. The first
// value of an option is the one that ssh uses: they come before the configuration of
// the user, whose files are neither read for these keys nor changed.
func keyOptions(host Host) []string {
	var options []string
	for _, option := range []string{
		"KnownHostsCommand=/bin/sh -c '" + keyScript + "' sh %f %t %K " + host.Keys,
		"FingerprintHash=sha256",
		"UserKnownHostsFile=none",
		"GlobalKnownHostsFile=none",
		"StrictHostKeyChecking=yes",
		"UpdateHostKeys=no",
		"CheckHostIP=no",
		// These two accept a server without looking for its key.
		"VerifyHostKeyDNS=no",
		"NoHostAuthenticationForLocalhost=no",
		// Nobody knows how a connection that is already open was checked.
		"ControlPath=none",
	} {
		options = append(options, "-o", option)
	}
	return options
}

// checked adds to the arguments of ssh for a host what checks its expected keys, if it
// has some. A bastion is reached by another ssh, which does not get these options.
func (c Connector) checked(host Host, arguments []string) ([]string, error) {
	if host.Keys == "" {
		return arguments, nil
	}
	for _, one := range strings.Fields(host.Keys) {
		if !IsFingerprint(one) {
			return nil, fmt.Errorf("%q is not the fingerprint of a host key", one)
		}
	}
	options := keyOptions(host)
	// What follows depends on the configuration of the user and on the version of ssh.
	command := exec.Command("ssh", append(append([]string{"-G"}, options...), append(c.options(host), "--", host.Address)...)...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var messages bytes.Buffer
	command.Stderr = &messages
	settings, err := command.Output()
	if err != nil {
		text := strings.TrimSpace(messages.String())
		if strings.Contains(strings.ToLower(text), "knownhostscommand") {
			return nil, fmt.Errorf("the ssh of this computer is too old to check a host_key, which needs OpenSSH 8.5 or later: %s", text)
		}
		return nil, fmt.Errorf("cannot read the configuration of ssh: %s", cmp.Or(text, err.Error()))
	}
	algorithms := ""
	for line := range strings.Lines(string(settings)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch name {
		case "hostkeyalgorithms":
			algorithms = plainAlgorithms(value)
		case "gssapikeyexchange":
			// Some systems add it to ssh. Kerberos then tells who the server is, and
			// its key is not looked for.
			options = append(options, "-o", "GSSAPIKeyExchange=no")
		}
	}
	if algorithms == "" {
		return nil, errors.New("the configuration of ssh leaves no type of host key to check host_key with (HostKeyAlgorithms)")
	}
	options = append(options, "-o", "HostKeyAlgorithms="+algorithms)
	logging.Debug("checking the key of a machine", "machine", host.Name(), "host_key", host.Keys, "algorithms", algorithms)
	return append(options, arguments...), nil
}

// plainAlgorithms leaves out of a list of algorithms those of the certificates: a server
// that has one would show it instead of its key.
func plainAlgorithms(list string) string {
	var kept []string
	for one := range strings.SplitSeq(list, ",") {
		if one != "" && !certificate.MatchString(one) {
			kept = append(kept, one)
		}
	}
	return strings.Join(kept, ",")
}

// explain returns what the messages of ssh mean when the server does not have an expected
// key. It is empty otherwise.
func (h Host) explain(messages string) string {
	shown := shownKey.FindStringSubmatch(messages)
	if h.Keys == "" || shown == nil {
		return ""
	}
	return fmt.Sprintf("its SSH server shows the key %s (%s), and host_key expects %s. "+
		"Another machine may answer at this address, or listen to the connection; the machine may have new keys, as after an installation; "+
		"or host_key only has the fingerprint of a key of another type. Nothing was sent. "+
		"Read the fingerprint on the machine itself, such as on its console, before you change host_key",
		shown[2], shown[1], strings.Join(strings.Fields(h.Keys), " or "))
}

// Refused reports a machine that answered and does not have an expected key: whatever ssh
// wrote, it is not unreachable.
type Refused struct {
	Reason string
	// Key is the fingerprint of the key that it shows, and Type the type of this key.
	Key, Type string
}

func (r *Refused) Error() string { return r.Reason }

// refusal returns an error, or what it means when the server does not have an expected key.
func (h Host) refusal(err error) error {
	if err == nil {
		return nil
	}
	if text := h.explain(err.Error()); text != "" {
		shown := shownKey.FindStringSubmatch(err.Error())
		return &Refused{Reason: text, Type: shown[1], Key: shown[2]}
	}
	return err
}
