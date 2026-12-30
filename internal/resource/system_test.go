// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"strings"
	"testing"
)

func TestSystemArguments(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBjzr165eV8/+awuNBdHAAZW1Deg4qUrYlgz/wMx9l8w"
	arguments := System{}.Arguments()
	tests := []struct{ argument, value, want string }{
		{"disk", "/dev/disk/by-id/nvme-Samsung_1", ""},
		{"disk", "/dev/sda", "another disk after a restart"},
		{"hostname", "web1.example.org", ""},
		{"hostname", "web 1", "not the name of a machine"},
		{"hostname", "a\nb", "not the name of a machine"},
		{"authorized_keys", key, ""},
		{"authorized_keys", key + " admin," + key, ""},
		{"authorized_keys", "", "Without a key"},
		{"authorized_keys", key + ",none", "not a public key"},
		{"authorized_keys", key + "\ncommand=x", "not a public key"},
		{"authorized_keys", `command="x" ` + key, "not a public key"},
		{"mirror", "http://deb.debian.org/debian", ""},
		{"mirror", "https://10.0.0.1:8080/debian", ""},
		{"mirror", "http://deb.debian.org/debian/", "a mirror of Debian"},
		{"mirror", "file:///srv", "a mirror of Debian"},
		{"mirror", "http://a/b [trusted=yes]", "a mirror of Debian"},
		{"mirror", "http://a/b\nTrusted: yes", "a mirror of Debian"},
		{"security_mirror", "ftp://a/b", "a mirror of Debian"},
	}
	for _, tt := range tests {
		if got := arguments[tt.argument].Check(tt.value); (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s = %q: got %q, want %q", tt.argument, tt.value, got, tt.want)
		}
	}
	for name := range arguments {
		if strings.Contains(name, "password") || strings.Contains(name, "check") || strings.Contains(name, "trust") {
			t.Errorf("%s: nothing sets a password, nor disables a check", name)
		}
	}
}

func TestSystemIsNeverRemoved(t *testing.T) {
	if (System{}).Removable(false) || (System{}).Removable(true) || (System{}).Delete("/", debian) == nil {
		t.Error("a system can be removed")
	}
	if Restorable("system") {
		t.Error("a system can be put back")
	}
}

func TestSystemFiles(t *testing.T) {
	object := System{}.Object(map[string]string{"disk": "/dev/disk/by-id/a", "hostname": "web1.example.org", "authorized_keys": "a", "mirror": "http://mirror/debian"})
	files := systemFiles(object.Options, map[string]string{"root_uuid": "r", "esp_uuid": "E"})
	const signed = "Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg\n"
	want := "Types: deb\nURIs: http://mirror/debian\nSuites: trixie trixie-updates\nComponents: main non-free-firmware\n" + signed +
		"\nTypes: deb\nURIs: http://security.debian.org/debian-security\nSuites: trixie-security\nComponents: main non-free-firmware\n" + signed
	if got := files["etc/apt/sources.list.d/debian.sources"]; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got := files["etc/hosts"]; !strings.Contains(got, "127.0.1.1 web1.example.org web1\n") {
		t.Errorf("got %s, want both names", got)
	}
	server := files["etc/ssh/sshd_config.d/10-tofa.conf"]
	for _, want := range []string{"\nHostKey /etc/ssh/ssh_host_ed25519_key\n", "\nPasswordAuthentication no\n", "\nKbdInteractiveAuthentication no\n", "\nPermitRootLogin prohibit-password\n"} {
		if !strings.Contains(server, want) {
			t.Errorf("got %s, want %q", server, want)
		}
	}
}

func TestFingerprintOfKey(t *testing.T) {
	got, err := fingerprintOfKey("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBjzr165eV8/+awuNBdHAAZW1Deg4qUrYlgz/wMx9l8w admin\n")
	if want := "SHA256:Y5i50e6xNM95fFJh0deDN9tCW6v9KNrVmuFdNKCSRFc"; err != nil || got != want {
		t.Errorf("got %s (%v), want %s, as ssh-keygen shows it", got, err, want)
	}
	for _, wrong := range []string{"", "ssh-ed25519", "ssh-ed25519 ***"} {
		if got, err := fingerprintOfKey(wrong); err == nil {
			t.Errorf("%q: got %s, want an error", wrong, got)
		}
	}
}
