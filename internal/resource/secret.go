// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	secretName = regexp.MustCompile(`(?i)(passw|passphrase|secret|credential|token|shadow|private|\.key$|\.p12$|\.pfx$|\.jks$|\.kdbx?$|\.keytab$|\.psk$|^\.?env$|\.env$|^\.?netrc$|^\.?pgpass$|^id_[a-z0-9]+$)`)

	// These say nothing by themselves, and look random.
	publicBlock  = regexp.MustCompile(`(?s)-----BEGIN (CERTIFICATE|PUBLIC KEY|DH PARAMETERS)-----.*?-----END (CERTIFICATE|PUBLIC KEY|DH PARAMETERS)-----`)
	sshPublicKey = regexp.MustCompile(`\b(ssh-|ecdsa-|sk-)[a-z0-9@.-]+ AAAA[A-Za-z0-9+/=]+`)

	// Settings of nginx whose names only look like those of a secret.
	nginxSetting = regexp.MustCompile(`\b((proxy|fastcgi|uwsgi|scgi|grpc|memcached)_pass|server_tokens)\b`)

	privateKey = regexp.MustCompile(`PRIVATE KEY|BEGIN OpenVPN Static key|PuTTY-User-Key-File|AGE-SECRET-KEY-`)
	// The address of a server, with a user and a password.
	secretURL = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^/\s:@"']*:[^/\s@"']+@`)
	// The sum of a password, as in shadow or htpasswd, and the forms of some
	// well known tokens.
	secretForm = regexp.MustCompile(`\$(1|2[abxy]?|5|6|7|y|gy|apr1|argon2[a-z]*|scrypt|pbkdf2[a-z0-9-]*)\$|\{S?SHA\d*\}|\b(AKIA|ASIA)[A-Z0-9]{16}\b|\bgh[a-z]_[A-Za-z0-9]{20}|\bgithub_pat_|\bglpat-|\bxox[a-z]-|\b[a-z]{2}_live_|\beyJ[A-Za-z0-9_-]+\.eyJ`)
	secretAuth = regexp.MustCompile(`\b[Bb]earer[ \t]+[A-Za-z0-9+/=._~-]{8,}|\b[Bb]asic[ \t]+[A-Za-z0-9+/]*[0-9][A-Za-z0-9+/]*`)

	// A name that announces a secret, what separates it from its value, and the
	// value.
	secretSetting = regexp.MustCompile(`(?i)(passw(?:or)?d|passwd|passphrase|passcode|\bpass\b|_pass\b|\bpwd\b|secret|token|credential|authorization|community|\bpsk\b|(?:api|access|private|preshared|pre_shared|pre-shared|shared|encryption|signing|master|auth|account|storage)[ _-]?key)([\w.-]*["'\]]*)([ \t]*(?:=>|:=|[:=,>])[ \t]*|[ \t]+)(\S.*)`)
	// In YAML, the value may be on the next lines.
	secretBlock = regexp.MustCompile(`(?i)(passw(or)?d|passphrase|secret|token|credential|key)s?["']?:[ \t]*$`)

	harmlessValue = regexp.MustCompile(`(?i)^["']?(yes|no|on|off|true|false|none|null|nil|optional|required)?["']?[;,]?$|^["']?/(etc|var|run|usr|srv|opt|home|root)/[\w./-]+["']?;?$`)

	longWord  = regexp.MustCompile(`[A-Za-z0-9+/_-]{32,}={0,2}`)
	hexNumber = regexp.MustCompile(`\b[0-9A-Fa-f]{32,}\b`)
)

// LooksSecret returns why a file may hold a secret, or an empty string. It
// prefers to be wrong about a file that holds none.
func LooksSecret(path string, content []byte) string {
	if secretName.MatchString(filepath.Base(path)) {
		return "its name is the one of a secret"
	}
	text := string(content)
	for _, harmless := range []*regexp.Regexp{publicBlock, sshPublicKey, nginxSetting} {
		text = harmless.ReplaceAllString(text, "")
	}
	switch {
	case privateKey.MatchString(text):
		return "it holds a private key"
	case secretURL.MatchString(text):
		return "it holds an address with a password"
	case secretForm.MatchString(text), secretAuth.MatchString(text):
		return "it holds what looks like a password or a token"
	}
	for line := range strings.Lines(text) {
		if secretBlock.MatchString(strings.TrimSpace(line)) || hasSecretSetting(line) {
			return "it holds a setting whose name is the one of a secret"
		}
	}
	if hexNumber.MatchString(text) {
		return "it holds what looks like a random value"
	}
	for _, word := range longWord.FindAllString(text, -1) {
		if looksRandom(word) {
			return "it holds what looks like a random value"
		}
	}
	return ""
}

func hasSecretSetting(line string) bool {
	line = strings.TrimSpace(line)
	comment := strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "//")
	for line != "" {
		at := secretSetting.FindStringSubmatchIndex(line)
		if at == nil {
			return false
		}
		separator, value := strings.TrimSpace(line[at[6]:at[7]]), strings.TrimSpace(line[at[8]:at[9]])
		// A comment is made of sentences, where these separate nothing.
		sentence := comment && (separator == "" || separator == ",")
		if !sentence && !harmlessValue.MatchString(value) {
			return true
		}
		line = line[at[8]:]
	}
	return false
}

// looksRandom tells whether a long word mixes capitals, small letters and
// digits, which a name or a path rarely does.
func looksRandom(word string) bool {
	return strings.ContainsAny(word, "0123456789") &&
		strings.ContainsAny(word, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") &&
		strings.ContainsAny(word, "abcdefghijklmnopqrstuvwxyz")
}
