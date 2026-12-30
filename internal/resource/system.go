// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// System is a Debian 13 that the live system installs on a disk of the type disk. The
// installation is done once: nothing changes it from the installed system, and nothing
// is ever formatted, nor installed over a finished one.
type System struct{}

// The attributes of a system. The identifier is chosen by the installation and kept on
// the installed system too.
const (
	distribution = "distribution"
	debian       = "debian"
	systemID     = "system_id"
	hostKey      = "host_key"
	// isRunning tells whether the machine runs the system: the live one does until then.
	isRunning = "running"

	restartTimeout = "restart_timeout"
)

const (
	defaultMirror         = "http://deb.debian.org/debian"
	defaultSecurityMirror = "http://security.debian.org/debian-security"
	debianSuite           = "trixie"
)

var validMirror = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]+)?(/[A-Za-z0-9._~-]+)*$`)

// Key returns the attribute that identifies a system: a machine runs one.
func (System) Key() string { return distribution }

// Needs tells that a system is installed on a disk that was prepared.
func (System) Needs() (typeName, argument string) { return "disk", "disk" }

// Arguments returns the arguments of a system.
func (System) Arguments() map[string]Argument {
	mirror := func(value string) string {
		if !validMirror.MatchString(value) {
			return "This is the address of a mirror of Debian, such as " + defaultMirror + ", without a / at its end."
		}
		return ""
	}
	return map[string]Argument{
		"disk":            {Required: true, Check: checkDevice},
		"hostname":        {Required: true, Option: true, Check: Hostname{}.Arguments()["name"].Check},
		"authorized_keys": {Required: true, List: true, Option: true, Check: checkPublicKeys},
		"mirror":          {Option: true, Check: mirror},
		"security_mirror": {Option: true, Check: mirror},
		restartTimeout:    {Option: true, Check: checkNumber},
	}
}

func checkPublicKeys(list string) string {
	check := AuthorizedKey{}.Arguments()["key"].Check
	for key := range strings.SplitSeq(list, ",") {
		if problem := check(key); problem != "" {
			return problem + " Without a key, nobody could enter."
		}
	}
	return ""
}

// Object returns the system that the arguments describe.
func (System) Object(arguments map[string]string) *Object {
	return &Object{
		Attributes: map[string]string{distribution: debian, "disk": arguments["disk"], isRunning: "true"},
		Options: copySet(arguments, map[string]string{"mirror": defaultMirror, "security_mirror": defaultSecurityMirror, restartTimeout: "900"},
			"hostname", "authorized_keys", "mirror", "security_mirror", restartTimeout),
	}
}

// Read returns a system without anything to recognise it.
func (s System) Read(root, name string) (*Object, error) { return s.ReadKnown(root, name, nil, nil) }

// Write installs a system.
func (s System) Write(root string, object *Object) error {
	_, err := s.WriteKnown(root, object, nil)
	return err
}

// PreparesSystem tells that the live system installs it.
func (System) PreparesSystem() {}

// Runs tells whether the machine runs the installed system.
func (System) Runs(attributes map[string]string) bool { return attributes[isRunning] == "true" }

// HostKeys returns the only key of the installed system.
func (System) HostKeys(attributes map[string]string) []string {
	if key := attributes[hostKey]; key != "" && key != absent {
		return []string{key}
	}
	return nil
}

// RestartTime is how long the firmware and the installed system may take to answer.
func (System) RestartTime(options map[string]string) time.Duration {
	seconds, err := strconv.Atoi(options[restartTimeout])
	if err != nil {
		seconds = 900
	}
	return time.Duration(seconds) * time.Second
}

// Removable is always false: a system that is no longer declared stays as it is.
func (System) Removable(bool) bool { return false }

// Delete is not possible.
func (System) Delete(string, string) error {
	return errors.New("a system is not deleted when it is no longer managed")
}

// systemRecord is what the installation writes on the system once it is finished.
type systemRecord struct {
	ID string `json:"id"`
	// Root is the identifier of the file system that it was installed on.
	Root string `json:"root_uuid"`
	// Given is the sum of what was asked for.
	Given string `json:"given"`
}

// sumOfOptions returns the sum of what an installation is asked for.
func sumOfOptions(options map[string]string) string {
	sum := sha256.New()
	for _, name := range []string{"authorized_keys", "hostname", "mirror", "security_mirror"} {
		_, _ = fmt.Fprintf(sum, "%s %q\n", name, options[name])
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// bareKey returns the type and the text of a public key, without its comment.
func bareKey(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return ""
	}
	return fields[0] + " " + fields[1]
}

// fingerprintOfKey returns the SHA256 fingerprint of a public key, as ssh shows it.
func fingerprintOfKey(line string) (string, error) {
	_, text, _ := strings.Cut(bareKey(line), " ")
	key, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(key) == 0 {
		return "", errors.New("the public key of the SSH server cannot be read")
	}
	sum := sha256.Sum256(key)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:]), nil
}

// linesOf returns a text whose lines are the elements of a list.
func linesOf(list ...string) string { return strings.Join(list, "\n") + "\n" }

// aptSources returns the sources of the packages, whose signatures are checked with the
// keys of Debian only.
func aptSources(options map[string]string) string {
	source := func(mirror, suites string) string {
		return linesOf("Types: deb", "URIs: "+mirror, "Suites: "+suites, "Components: main non-free-firmware", "Signed-By: "+debianKeyring)
	}
	return source(options["mirror"], debianSuite+" "+debianSuite+"-updates") + "\n" + source(options["security_mirror"], debianSuite+"-security")
}

// debianKeyring has the keys that sign the packages of Debian, on the live system and on
// the installed one.
const debianKeyring = "/usr/share/keyrings/debian-archive-keyring.gpg"

// systemPackages are those of an installed system, besides the essential ones: what
// starts it with each firmware, its network and its SSH server.
var systemPackages = []string{
	"dbus", "dosfstools", "e2fsprogs", "initramfs-tools", "iproute2", "kmod", "linux-image-amd64", "openssh-server",
	"systemd-resolved", "systemd-sysv", "systemd-timesyncd", "udev", "zstd",
	"efibootmgr", "grub-efi-amd64", "grub-efi-amd64-signed", "grub-pc-bin", "grub2-common", "shim-signed",
}

// systemFiles returns the files of an installed system that come from the options and
// from the identifiers of its disk.
func systemFiles(options, disk map[string]string) map[string]string {
	name := options["hostname"]
	short, _, _ := strings.Cut(name, ".")
	names := name
	if short != name {
		names += " " + short
	}
	return map[string]string{
		"etc/apt/sources.list.d/debian.sources": aptSources(options),
		"etc/hostname":                          name + "\n",
		"etc/hosts":                             linesOf("127.0.0.1 localhost", "127.0.1.1 "+names, "::1 localhost ip6-localhost ip6-loopback", "ff02::1 ip6-allnodes", "ff02::2 ip6-allrouters"),
		"etc/fstab": linesOf(
			"UUID="+disk[fileSystemUUID("root")]+" / ext4 errors=remount-ro 0 1",
			"UUID="+disk[fileSystemUUID("esp")]+" /boot/efi vfat umask=0077 0 1"),
		"etc/systemd/resolved.conf.d/10-tofa.conf": linesOf("# The SSH server alone listens to the network.", "[Resolve]", "LLMNR=no", "MulticastDNS=no"),
		"etc/ssh/sshd_config.d/10-tofa.conf": linesOf(
			"# Nobody has a password: a key is the only way in.",
			"HostKey /"+systemHostKey,
			"PasswordAuthentication no",
			"KbdInteractiveAuthentication no",
			"PermitRootLogin prohibit-password"),
	}
}

// systemHostKey is the only key of the SSH server.
const systemHostKey = "etc/ssh/ssh_host_ed25519_key"
