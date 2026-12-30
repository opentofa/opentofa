// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// otherKey is the fingerprint of a key that no server has.
const otherKey = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// server is an SSH server of this computer, for one test.
type server struct {
	directory, port string
	log             string
}

// keygen runs ssh-keygen and returns what it writes.
func keygen(t *testing.T, arguments ...string) string {
	t.Helper()
	out, err := exec.Command("ssh-keygen", arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("ssh-keygen %v: %v: %s", arguments, err, out)
	}
	return string(out)
}

// serveSSH starts a server that has a key of each given type, and settings. The test is
// skipped when this computer has none, or one that cannot be used.
func serveSSH(t *testing.T, settings string, types ...string) *server {
	t.Helper()
	program, err := exec.LookPath("sshd")
	if err != nil {
		if program, err = exec.LookPath("/usr/sbin/sshd"); err != nil {
			t.Skip("this computer has no SSH server")
		}
	}
	if program, err = filepath.Abs(program); err != nil {
		t.Fatal(err)
	}
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(reserved.Addr().String())
	_ = reserved.Close()
	s := &server{directory: t.TempDir(), port: port}
	s.log = filepath.Join(s.directory, "log")
	keygen(t, "-q", "-t", "ed25519", "-N", "", "-f", s.path("user"))
	text := "ListenAddress 127.0.0.1\nPort " + port + "\nAuthorizedKeysFile " + s.path("user.pub") + "\nStrictModes no\nPidFile none\n"
	for _, one := range types {
		keygen(t, "-q", "-t", one, "-N", "", "-f", s.path(one))
		text += "HostKey " + s.path(one) + "\n"
	}
	text += strings.ReplaceAll(settings, "DIR", s.directory)
	s.write(t, "sshd_config", text)
	command := exec.Command(program, "-D", "-f", s.path("sshd_config"), "-E", s.log)
	if strings.Contains(settings, "HostCertificate") {
		keygen(t, "-q", "-t", "ed25519", "-N", "", "-f", s.path("authority"))
		keygen(t, "-q", "-s", s.path("authority"), "-h", "-I", "test", "-n", "127.0.0.1", s.path(types[0]+".pub"))
	}
	if out, err := exec.Command(program, "-t", "-f", s.path("sshd_config")).CombinedOutput(); err != nil {
		t.Skipf("the SSH server of this computer cannot be used: %v: %s", err, out)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if one, err := net.Dial("tcp", "127.0.0.1:"+port); err == nil {
			_ = one.Close()
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("the SSH server does not answer: %v: %s", err, s.logged(t))
		}
	}
	return s
}

func (s *server) path(name string) string { return filepath.Join(s.directory, name) }

func (s *server) write(t *testing.T, name, text string) string {
	t.Helper()
	if err := os.WriteFile(s.path(name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return s.path(name)
}

func (s *server) logged(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile(s.log)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func (s *server) fingerprint(t *testing.T, kind string) string {
	t.Helper()
	return strings.Fields(keygen(t, "-l", "-f", s.path(kind+".pub")))[1]
}

// known returns the line of the known hosts for a key of the server.
func (s *server) known(t *testing.T, kind string) string {
	t.Helper()
	key, err := os.ReadFile(s.path(kind + ".pub"))
	if err != nil {
		t.Fatal(err)
	}
	return "[127.0.0.1]:" + s.port + " " + string(key)
}

// connector returns a connector with a configuration of ssh: settings for the server,
// under the name machine, and the known hosts.
func (s *server) connector(t *testing.T, known, settings string) Connector {
	t.Helper()
	s.write(t, "known_hosts", known)
	return Connector{Agents: transporttest.Agents(t), SSHConfig: s.write(t, "ssh_config", "Host machine\n  HostName 127.0.0.1\n  Port "+s.port+"\n"+
		settings+"\nHost *\n  IdentityFile "+s.path("user")+"\n  IdentitiesOnly yes\n  IdentityAgent none\n  UserKnownHostsFile "+s.path("known_hosts")+"\n")}
}

// reach connects to the machine and has its agent read a file.
func reach(c Connector, host Host) error {
	machine, err := c.Connect(host)
	if err != nil {
		return err
	}
	_, err = machine.Do(agent.Request{Operation: agent.Read, Type: "file", Key: "/none"})
	return errors.Join(err, machine.Close())
}

// wantReached checks an error, which has the text want when it is not empty.
func wantReached(t *testing.T, err error, want ...string) {
	t.Helper()
	if len(want) == 0 && err != nil {
		t.Errorf("got %v, want the machine to be reached", err)
	}
	for _, one := range want {
		if err == nil || !strings.Contains(err.Error(), one) {
			t.Errorf("got %v, want %q", err, one)
		}
	}
}

func TestHostKey(t *testing.T) {
	s := serveSSH(t, "", "ed25519", "rsa")
	right, rsa := s.fingerprint(t, "ed25519"), s.fingerprint(t, "rsa")
	if err := reach(s.connector(t, s.known(t, "ed25519"), ""), Host{Address: "machine"}); err != nil {
		t.Skipf("nobody can open a session here: %v: %s", err, s.logged(t))
	}
	wrong := strings.Replace(s.known(t, "ed25519"), strings.Fields(s.known(t, "ed25519"))[2], strings.Fields(s.known(t, "rsa"))[2], 1)
	refused := []string{"shows the key " + right + " (ssh-ed25519)", "expects " + otherKey, "on its console"}
	tests := []struct {
		name, known, settings, keys string
		want                        []string
	}{
		{"unknown host without a key", "", "", "", []string{"Host key verification failed"}},
		{"right key", "", "", right, nil},
		{"one of several keys", "", "", otherKey + " " + right, nil},
		{"right key and another known one", wrong, "", right, nil},
		{"wrong key and a known host", s.known(t, "ed25519"), "", otherKey, refused},
		{"several wrong keys", "", "", otherKey + " " + rsa, []string{"expects " + otherKey + " or " + rsa}},
		{"other type of key", "", "", rsa, []string{"key of another type"}},
		{"type of the configuration", "", "HostKeyAlgorithms rsa-sha2-512", rsa, nil},
		{"alias", "", "HostKeyAlias other,name*", right, nil},
		{"alias and a wrong key", "", "HostKeyAlias other", otherKey, refused},
		{"accepting configuration", "", "StrictHostKeyChecking no", otherKey, refused},
		{"no check for this computer", "", "NoHostAuthenticationForLocalhost yes", otherKey, refused},
		{"other command for the keys", "", "KnownHostsCommand /bin/echo %H %t %K", otherKey, refused},
		{"other form of the fingerprints", "", "FingerprintHash md5\n  CheckHostIP yes\n  UpdateHostKeys yes", right, nil},
		{"no fingerprint", "", "", "%h;id", []string{`"%h;id" is not the fingerprint`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := s.connector(t, tt.known, tt.settings)
			before := strings.Count(s.logged(t), "Accepted publickey")
			wantReached(t, reach(c, Host{Address: "machine", Keys: tt.keys}), tt.want...)
			if after := strings.Count(s.logged(t), "Accepted publickey"); (after > before) != (tt.want == nil) {
				t.Errorf("got %d sessions, want one only when the key is right", after-before)
			}
			if known, err := os.ReadFile(s.path("known_hosts")); err != nil || string(known) != tt.known {
				t.Errorf("got the known hosts %q and %v, want them as they were", known, err)
			}
		})
	}
	t.Run("tunnel", func(t *testing.T) {
		c, target := s.connector(t, s.known(t, "ed25519"), ""), api(t)
		opened := tunnel(t, c, Host{Address: "machine", Keys: right}, target)
		if text, err := get(opened.Address()); err != nil || text != "hello" {
			t.Errorf("got %q and %v, and the error %v of the tunnel", text, err, opened.Err())
		}
		opened = tunnel(t, c, Host{Address: "machine", Keys: otherKey}, target)
		if text, err := get(opened.Address()); err == nil {
			t.Errorf("got %q through a tunnel to another machine", text)
		}
		wantReached(t, opened.Err(), append(refused, "cannot reach machine: its SSH server")...)
	})
	t.Run("provider", func(t *testing.T) {
		c, reached := s.connector(t, s.known(t, "ed25519"), ""), errors.New("reached")
		for keys, want := range map[string][]string{right: {"reached"}, otherKey: append(refused, "cannot reach machine: its SSH server")} {
			_, err := c.Send(context.Background(), Host{Address: "machine", Keys: keys}, false, func(string) (string, error) { return "", reached })
			wantReached(t, err, want...)
		}
	})
	t.Run("open connection", func(t *testing.T) {
		// The path of a socket is short.
		short, err := os.MkdirTemp("", "key")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.RemoveAll(short) }()
		control := filepath.Join(short, "ssh")
		c := s.connector(t, s.known(t, "ed25519"), "ControlPath "+control)
		master := exec.Command("ssh", "-F", c.SSHConfig, "-M", "-N", "machine")
		if err := master.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = master.Process.Kill()
			_ = master.Wait()
		}()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(control); err == nil {
				break
			}
		}
		// It is shared, without any check, unless a key is expected.
		s.write(t, "known_hosts", "")
		wantReached(t, reach(c, Host{Address: "machine"}))
		wantReached(t, reach(c, Host{Address: "machine", Keys: otherKey}), refused...)
		wantReached(t, reach(c, Host{Address: "machine", Keys: right}))
	})
}

// TestHostKeyCertificate reaches a server that has a certificate for its key.
func TestHostKeyCertificate(t *testing.T) {
	s := serveSSH(t, "HostCertificate DIR/ed25519-cert.pub\n", "ed25519")
	authority, err := os.ReadFile(s.path("authority.pub"))
	if err != nil {
		t.Fatal(err)
	}
	c := s.connector(t, "@cert-authority * "+string(authority), "")
	if err := reach(c, Host{Address: "machine"}); err != nil {
		t.Skipf("nobody can open a session here: %v: %s", err, s.logged(t))
	}
	wantReached(t, reach(c, Host{Address: "machine", Keys: s.fingerprint(t, "ed25519")}))
	wantReached(t, reach(c, Host{Address: "machine", Keys: otherKey}), "shows the key "+s.fingerprint(t, "ed25519"))
	c = s.connector(t, "", "HostKeyAlgorithms ssh-ed25519-cert-v01@openssh.com")
	wantReached(t, reach(c, Host{Address: "machine", Keys: s.fingerprint(t, "ed25519")}), "leaves no type of host key")
}

// TestHostKeyBehindABastion checks the key of the machine, and leaves the one of the
// bastion to the configuration of ssh.
func TestHostKeyBehindABastion(t *testing.T) {
	bastion, s := serveSSH(t, "", "ed25519"), serveSSH(t, "", "ed25519")
	jump := "  ProxyJump bastion\nHost bastion\n  HostName 127.0.0.1\n  Port " + bastion.port + "\n  IdentityFile " + bastion.path("user")
	right := s.fingerprint(t, "ed25519")
	c := s.connector(t, bastion.known(t, "ed25519")+s.known(t, "ed25519"), jump)
	if err := reach(c, Host{Address: "machine"}); err != nil {
		t.Skipf("nobody can open a session here: %v: %s%s", err, bastion.logged(t), s.logged(t))
	}
	c = s.connector(t, bastion.known(t, "ed25519"), jump)
	wantReached(t, reach(c, Host{Address: "machine", Keys: right}))
	wantReached(t, reach(c, Host{Address: "machine", Keys: otherKey}), "shows the key "+right)
	// The key of the bastion is not the one of the machine.
	wantReached(t, reach(c, Host{Address: "machine", Keys: bastion.fingerprint(t, "ed25519")}), "shows the key "+right)
	c = s.connector(t, s.known(t, "ed25519"), jump)
	wantReached(t, reach(c, Host{Address: "machine", Keys: right}), "Host key verification failed")
}

func TestHostKeyOptions(t *testing.T) {
	ssh := func(t *testing.T, script string) {
		directory := t.TempDir()
		if err := os.WriteFile(filepath.Join(directory, "ssh"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	host := Host{Address: "web", Keys: otherKey}
	t.Run("system that adds Kerberos", func(t *testing.T) {
		ssh(t, "echo gssapikeyexchange yes; echo hostkeyalgorithms ssh-mldsa44-ed25519-cert,ssh-ed25519,ecdsa-sha2-nistp256-cert-v01@openssh.com,sk-ssh-ed25519@openssh.com")
		arguments, err := Connector{}.checked(host, []string{"--", "web"})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"StrictHostKeyChecking=yes", "GSSAPIKeyExchange=no", "VerifyHostKeyDNS=no", "UpdateHostKeys=no", "GlobalKnownHostsFile=none", "ControlPath=none", "HostKeyAlgorithms=ssh-ed25519,sk-ssh-ed25519@openssh.com"} {
			if !slices.Contains(arguments, want) {
				t.Errorf("got %q, want %s", arguments, want)
			}
		}
	})
	t.Run("old ssh", func(t *testing.T) {
		ssh(t, "echo 'command-line: line 0: Bad configuration option: knownhostscommand' >&2; exit 255")
		for name, err := range map[string]error{"agent": reach(Connector{}, host), "provider": func() error {
			_, err := Connector{}.Send(context.Background(), host, false, nil)
			return err
		}()} {
			if err == nil || !strings.Contains(err.Error(), "needs OpenSSH 8.5 or later") {
				t.Errorf("%s: got %v", name, err)
			}
		}
	})
	t.Run("wrong configuration", func(t *testing.T) {
		ssh(t, "echo no such file >&2; exit 255")
		_, err := Connector{}.checked(host, nil)
		wantReached(t, err, "cannot read the configuration of ssh: no such file")
	})
	t.Run("no key expected", func(t *testing.T) {
		ssh(t, "exit 1")
		if arguments, err := (Connector{}).checked(Host{Address: "web"}, []string{"a"}); err != nil || fmt.Sprint(arguments) != "[a]" {
			t.Errorf("got %q and %v, want nothing more", arguments, err)
		}
	})
}

func TestIsFingerprint(t *testing.T) {
	for text, want := range map[string]bool{
		otherKey: true, "": false, "SHA256:": false, otherKey + "=": false, otherKey + " ": false, otherKey + "\n": false,
		strings.TrimPrefix(otherKey, "SHA256:"): false, "MD5:16:27:ac:a5:76:28:2d:36:63:1b:56:4d:eb:df:a6:48": false,
		"SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA'": false,
	} {
		if got := IsFingerprint(text); got != want {
			t.Errorf("%q: got %t", text, got)
		}
	}
}
