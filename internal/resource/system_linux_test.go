// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const (
	adminKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBjzr165eV8/+awuNBdHAAZW1Deg4qUrYlgz/wMx9l8w"
	otherKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEqH4Hq0q0q0q0q0q0q0q0q0q0q0q0q0q0q0q0q0q0q0"
)

// fakeSystem is a live system with a prepared disk. Its programs are scripts: the
// partition of the system is a directory, which mount puts at its place with a link.
type fakeSystem struct {
	*fakeDisk
	// root is what the partition of the system holds, and known what is known of the disk.
	root    string
	known   map[string]string
	options map[string]string
}

// failing is the start of a script that fails when it is asked to, once it did a part of
// its work.
const failing = `echo "${0##*/} $*" >>"$FAKE/log"; fail() { [ ! -e "$FAKE/fail.$1" ] || { echo "E: $1 is broken" >&2; exit 1; }; }; `

func newFakeSystem(t *testing.T) *fakeSystem {
	t.Helper()
	d := newFakeDisk(t)
	made, err := d.write("")
	d.check(err)
	s := &fakeSystem{fakeDisk: d, root: d.path("parts/vda3"), known: map[string]string{}}
	for name, value := range made {
		s.known[NeededName("disk", name)] = value
	}
	s.options = map[string]string{"disk": d.name, "hostname": "web1.example.org", "authorized_keys": otherKey + "\n," + adminKey + " admin\n"}
	d.check(os.MkdirAll(filepath.Join(s.root, "lost+found"), 0o755))
	d.check(os.MkdirAll(d.path("network"), 0o755))
	write(t, d.path("network/80-live.network"), "[Match]\nType=ether\n")
	write(t, d.path("cmdline"), "BOOT_IMAGE=/live/vmlinuz quiet console=tty0 console=ttyS0,115200 console=$(reboot) tofa.key=a:b\n")
	write(t, d.path("resolv.conf"), "nameserver 10.0.0.1\n")
	write(t, filepath.Join(liveMarker, "authorized_keys"), adminKey+"\n")

	installed, line, table, dirs, names, mounts, apart, confined := installedRoot, kernelLine, firmwareTable, networkDirs, resolvConf, threadMounts, apartFromMounts, confine
	t.Cleanup(func() {
		installedRoot, kernelLine, firmwareTable, networkDirs, resolvConf, threadMounts, apartFromMounts, confine = installed, line, table, dirs, names, mounts, apart, confined
	})
	installedRoot, kernelLine, firmwareTable, networkDirs, resolvConf, threadMounts = s.root, d.path("cmdline"), d.path("efi"), []string{d.path("none"), d.path("network")}, d.path("resolv.conf"), mountInfo
	apartFromMounts = func(call func() error) error { return call() }
	confine = func(*exec.Cmd) {}
	t.Setenv("WORK", d.dir)
	for name, script := range map[string]string{
		"mount": failing + `fail mount
for on; do from=$last; last=$on; done
case $from in
  */vda*) number=$(cat "$WORK/sys/vda/${from##*/}/dev") ;;
  *) number=0:9 ;;
esac
[ ! -e "$FAKE/swapped" ] || number=8:99
case $from in */vda3) rmdir "$on" && ln -s "$WORK/parts/vda3" "$on" ;; esac
echo "99 34 $number / $on rw - ext4 $from rw" >>"$WORK/mountinfo"` + "\n",
		"umount": failing + `for on; do :; done
grep -v " $on[ /]" "$WORK/mountinfo" >"$FAKE/mounts"; cat "$FAKE/mounts" >"$WORK/mountinfo"
[ ! -L "$on" ] || { rm "$on"; mkdir "$on"; }` + "\n",
		"systemd-run": failing + "fail systemd-run\n",
		"dpkg-query": `echo "installed dpkg amd64 1
installed firmware-realtek all 1
removed firmware-gone all 1"` + "\n",
		"debootstrap": failing + `for one; do mirror=$target; target=$one; done; target=$mirror
mkdir -p "$target/usr/lib" "$target/etc/ssh" "$target/boot" "$target/root" "$target/proc" "$target/sys" "$target/dev"
echo "VERSION_CODENAME=$(cat "$FAKE/release")" >"$target/usr/lib/os-release"
echo partial >"$target/half"; fail debootstrap; rm "$target/half"` + "\n",
		"chroot": `root=$1; shift; echo "in $*" >>"$FAKE/log"
fail() { [ ! -e "$FAKE/fail.$1" ] || { echo "E: $1 is broken" >&2; exit 1; }; }
fail "$1"
case "$*" in
  debconf*) cat >>"$FAKE/log" ;;
  *" install "*) touch "$root/boot/vmlinuz-6" "$root/boot/initrd.img-6" "$root/etc/ssh/ssh_host_rsa_key" ;;
  ssh-keygen*) echo secret >"$root/etc/ssh/ssh_host_ed25519_key"; echo "` + otherKey + ` web1" >"$root/etc/ssh/ssh_host_ed25519_key.pub" ;;
  *i386-pc*) mkdir -p "$root/boot/grub/i386-pc"; touch "$root/boot/grub/i386-pc/core.img" ;;
  *x86_64-efi*) mkdir -p "$root/boot/efi/EFI/BOOT" "$root/boot/efi/EFI/debian"
    touch "$root/boot/efi/EFI/debian/shimx64.efi"; [ -e "$FAKE/no-removable" ] || touch "$root/boot/efi/EFI/BOOT/BOOTX64.EFI" ;;
  update-grub*) touch "$root/boot/grub/grub.cfg" ;;
esac` + "\n",
	} {
		s.check(os.WriteFile(filepath.Join(d.fake, name), []byte("#!/bin/sh\n"+script), 0o700))
	}
	write(t, filepath.Join(d.fake, "release"), "trixie\n")
	s.forgetLog()
	return s
}

func (s *fakeSystem) forgetLog() {
	s.Helper()
	write(s.T, filepath.Join(s.fake, "log"), "")
}

func (s *fakeSystem) wanted() *Object { return System{}.Object(s.options) }

// read reads the system with what the state has of it, if anything.
func (s *fakeSystem) read(recorded map[string]string) (*Object, error) {
	return System{}.ReadKnown("/", debian, s.wanted(), s.with(recorded))
}

func (s *fakeSystem) with(recorded map[string]string) map[string]string {
	all := map[string]string{}
	for _, from := range []map[string]string{s.known, recorded} {
		for name, value := range from {
			all[name] = value
		}
	}
	return all
}

func (s *fakeSystem) install() (map[string]string, error) {
	return System{}.WriteKnown("/", s.wanted(), s.known)
}

// installed returns what recognises a system that was installed.
func (s *fakeSystem) installed() map[string]string {
	s.Helper()
	made, err := s.install()
	s.check(err)
	return made
}

// start makes the installed system the running one.
func (s *fakeSystem) start() {
	write(s.T, mountInfo, strings.Replace(installedMounts, "8:3", readTrimmed(s.T, s.path("sys/vda/vda3/dev")), 1))
}

func readTrimmed(t *testing.T, path string) string {
	t.Helper()
	return strings.TrimSpace(readText(t, path))
}

func (s *fakeSystem) unmounted() {
	s.Helper()
	if text := readText(s.T, mountInfo); strings.Contains(text, systemTarget()) {
		s.Errorf("something is still mounted: %s", text)
	}
}

func (s *fakeSystem) text(name string) string {
	s.Helper()
	return readText(s.T, filepath.Join(s.root, name))
}

func TestSystemIsInstalledOnce(t *testing.T) {
	s := newFakeSystem(t)
	if found, err := s.read(nil); err != nil || found != nil {
		t.Fatalf("got %+v (%v), want no system", found, err)
	}
	if log := s.log(); !strings.Contains(log, "ro,noload") || strings.Contains(log, "rw") {
		t.Errorf("got %s, want a partition that the plan does not change", log)
	}
	made := s.installed()
	s.unmounted()
	const key = "SHA256:"
	if made[systemID] == "" || made["root_uuid"] != s.known["disk.root_uuid"] || !strings.HasPrefix(made[hostKey], key) {
		t.Errorf("got %v, want what recognises the system", made)
	}
	log := s.log()
	for _, want := range []string{
		"debootstrap --variant=minbase --force-check-gpg --keyring=/usr/share/keyrings/debian-archive-keyring.gpg --include=ca-certificates trixie " + systemTarget() + " http://deb.debian.org/debian\n",
		"--option APT::Update::Error-Mode=any update\n",
		" full-upgrade\n",
		" firmware-realtek\n",
		"grub2/force_efi_extra_removable boolean true\n",
		"grub2/update_nvram boolean false\n",
		"in grub-install --target=i386-pc " + s.path("dev/vda") + "\n",
		"--uefi-secure-boot --force-extra-removable --no-nvram\n",
		"in systemctl --quiet enable ssh.service systemd-networkd.service",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("got %s, want %q", log, want)
		}
	}
	for _, never := range []string{"mkfs", "sfdisk", "firmware-gone", "unauthenticated", "no-check-gpg", "vda4"} {
		if strings.Contains(log, never) {
			t.Errorf("got %s, want no %s", log, never)
		}
	}
	for name, want := range map[string]string{
		"etc/hostname":                          "web1.example.org\n",
		"etc/machine-id":                        "",
		"etc/fstab":                             "UUID=" + s.known["disk.root_uuid"] + " / ext4 errors=remount-ro 0 1\nUUID=" + s.known["disk.esp_uuid"] + " /boot/efi vfat umask=0077 0 1\n",
		"root/.ssh/authorized_keys":             otherKey + "\n" + adminKey + " admin\n",
		"etc/systemd/network/80-live.network":   "[Match]\nType=ether\n",
		"etc/default/grub.d/tofa.cfg":           "GRUB_CMDLINE_LINUX=\"console=tty0 console=ttyS0,115200\"\n",
		"run/systemd/resolve/stub-resolv.conf":  "nameserver 10.0.0.1\n",
		"etc/apt/sources.list.d/debian.sources": aptSources(s.wanted().Options),
	} {
		if got := s.text(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	for name, want := range map[string]fs.FileMode{"root/.ssh": 0o700, "root/.ssh/authorized_keys": 0o600, "etc/fstab": 0o644} {
		if info, err := os.Stat(filepath.Join(s.root, name)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: got %v (%v), want %v", name, info, err, want)
		}
	}
	for _, name := range []string{unfinishedFile, "usr/sbin/policy-rc.d", "etc/apt/sources.list", "etc/ssh/ssh_host_rsa_key"} {
		if exists(s.root, name) {
			t.Errorf("%s is still there", name)
		}
	}

	s.forgetLog()
	found, err := s.read(made)
	if err != nil || found.Attributes[isRunning] != "false" || (System{}).Runs(found.Attributes) || found.Attributes[systemID] != made[systemID] || found.Attributes[hostKey] != made[hostKey] {
		t.Errorf("got %+v (%v), want the system that was installed and does not run", found, err)
	}
	// Its result did not reach the state.
	if again, err := s.read(nil); err != nil || !again.Equal(found) {
		t.Errorf("got %+v (%v), want the same system", again, err)
	}
	s.options["hostname"] = "web2"
	if found, err := s.read(made); err != nil || found == nil {
		t.Errorf("got %+v (%v), want the same system with another name", found, err)
	}
	for name, try := range map[string]func() error{
		"read":  func() error { _, err := s.read(nil); return err },
		"write": func() error { _, err := s.install(); return err },
	} {
		if err := try(); err == nil || !strings.Contains(err.Error(), "Nothing is installed over it") {
			t.Errorf("%s: got %v, want an error", name, err)
		}
	}
	s.unmounted()
	if log := s.log(); strings.Contains(log, "debootstrap") || s.text("etc/hostname") != "web1.example.org\n" {
		t.Errorf("got %s, want the system as it was", log)
	}
}

func TestSystemWithUEFI(t *testing.T) {
	s := newFakeSystem(t)
	s.check(os.Mkdir(firmwareTable, 0o755))
	s.installed()
	if log := s.log(); strings.Contains(log, "nvram") || !strings.Contains(log, "--target=i386-pc") {
		t.Errorf("got %s, want an entry in the firmware, and GRUB for BIOS too", log)
	}
}

func TestInstalledSystemIsRecognised(t *testing.T) {
	s := newFakeSystem(t)
	made := s.installed()
	s.start()
	s.forgetLog()
	found, err := s.read(made)
	if err != nil || !found.Satisfies(s.wanted()) {
		t.Fatalf("got %+v (%v), want the system", found, err)
	}
	if !(System{}).Runs(found.Attributes) {
		t.Errorf("got %v, want a system that runs", found.Attributes)
	}
	made[isRunning] = "true"
	for name, value := range made {
		if found.Attributes[name] != value {
			t.Errorf("%s: got %q, want %q", name, found.Attributes[name], value)
		}
	}
	// A difference is told, and nothing is installed again.
	write(t, filepath.Join(s.root, systemHostKey+".pub"), adminKey+" new\n")
	if found, err = s.read(made); err != nil || found.Attributes[hostKey] == made[hostKey] || !found.Satisfies(s.wanted()) {
		t.Errorf("got %+v (%v), want another key and nothing to do", found, err)
	}
	if _, err := s.install(); err == nil || !strings.Contains(err.Error(), "does not run the live system") {
		t.Errorf("got %v, want an error", err)
	}

	refused := func(name string, recorded map[string]string, want string) {
		t.Helper()
		if found, err := s.read(recorded); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %+v (%v), want %q", name, found, err, want)
		}
	}
	refused("nothing in the state", nil, "does not run the live system")
	refused("another system", map[string]string{systemID: "other"}, "not the one that was installed")
	write(t, filepath.Join(s.root, unfinishedFile), "")
	refused("not finished", made, "not the one that was installed")
	s.check(os.Remove(filepath.Join(s.root, unfinishedFile)))
	write(t, mountInfo, "34 1 8:77 / / rw - ext4 /dev/vdb3 rw\n")
	refused("another disk", made, "the running system is not on this disk")
	s.start()
	write(t, filepath.Join(s.root, systemFile), "{")
	refused("damaged record", made, "is damaged")
	s.check(os.Remove(filepath.Join(s.root, systemFile)))
	refused("no record", made, "not the one that was installed")
	if log := s.log(); log != "" {
		t.Errorf("got %s, want nothing changed", log)
	}
}

func TestInterruptedInstallationStartsAgain(t *testing.T) {
	for _, program := range []string{"debootstrap", "debconf-set-selections", "apt-get", "ssh-keygen", "systemctl", "grub-install", "update-grub"} {
		t.Run(program, func(t *testing.T) {
			s := newFakeSystem(t)
			broken := filepath.Join(s.fake, "fail."+program)
			write(t, broken, "")
			if _, err := s.install(); err == nil || !strings.Contains(err.Error(), "the next apply starts it again") || !strings.Contains(err.Error(), "E: "+program+" is broken") {
				t.Fatalf("got %v, want the error of %s", err, program)
			}
			s.unmounted()
			if found, err := s.read(nil); err != nil || found != nil {
				t.Errorf("live system: got %+v (%v), want no system", found, err)
			}
			write(t, filepath.Join(s.root, "leftover"), "")
			s.check(os.Remove(broken))
			made := s.installed()
			if exists(s.root, "leftover") || exists(s.root, "half") {
				t.Error("what the first installation left is still there")
			}
			if found, err := s.read(made); err != nil || found == nil {
				t.Errorf("got %+v (%v), want the system", found, err)
			}
		})
	}
}

// A system that was stopped just before the end has its record, and is not finished.
func TestInstallationStoppedAtTheEnd(t *testing.T) {
	s := newFakeSystem(t)
	made := s.installed()
	write(t, filepath.Join(s.root, unfinishedFile), "")
	if found, err := s.read(made); err != nil || found != nil {
		t.Errorf("got %+v (%v), want no system", found, err)
	}
	if again := s.installed(); again[systemID] == made[systemID] {
		t.Error("the system was not installed again")
	}
}

func TestInstallationLeavesTheLiveSystemAlone(t *testing.T) {
	s := newFakeSystem(t)
	outside := s.path("outside")
	s.check(os.MkdirAll(filepath.Join(outside, "ssh"), 0o755))
	write(t, filepath.Join(outside, "hostname"), "live\n")
	write(t, filepath.Join(s.root, unfinishedFile), "")
	s.check(os.Symlink(outside, filepath.Join(s.root, "etc")))
	s.installed()
	if got := readText(t, filepath.Join(outside, "hostname")); got != "live\n" {
		t.Errorf("got %q: the live system was changed", got)
	}
	// A package can also put a link there.
	i := &installation{target: s.root}
	var err error
	i.root, err = os.OpenRoot(s.root)
	s.check(err)
	defer func() { s.check(i.root.Close()) }()
	s.check(os.Symlink(outside, filepath.Join(s.root, "escape")))
	if err := i.write("escape/hostname", "x", 0o644); err == nil {
		t.Error("a link leads out of the new system")
	}
}

func TestSystemThatIsRefused(t *testing.T) {
	uuid := strings.Repeat("0", 8)
	tests := []struct {
		name  string
		spoil func(s *fakeSystem)
		want  string
		// late tells that only the installation can see it.
		late bool
	}{
		{"installed system", func(s *fakeSystem) { s.fakeDisk.installed() }, "does not run the live system", false},
		{"disk that is not in the state", func(s *fakeSystem) { clear(s.known) }, "the state has no resource that prepared", true},
		{"other table", func(s *fakeSystem) { s.known["disk.table_uuid"] = uuid }, "are not those that the type disk made", false},
		{"other partition", func(s *fakeSystem) { s.known["disk.root_partuuid"] = uuid }, "are not those that the type disk made", false},
		{"other file system", func(s *fakeSystem) { s.known["disk.root_uuid"] = uuid }, "are not those that the type disk made", false},
		{"other EFI partition", func(s *fakeSystem) { s.known["disk.esp_uuid"] = uuid }, "are not those that the type disk made", false},
		{"incomplete state", func(s *fakeSystem) { delete(s.known, "disk.esp_partuuid") }, "are not those that the type disk made", false},
		{"no such disk", func(s *fakeSystem) { s.check(os.Remove(s.name)) }, "there is no such disk", false},
		{"disk in use", func(s *fakeSystem) {
			write(s.T, mountInfo, liveMounts+"40 34 8:3 / /srv rw - ext4 /dev/vda3 rw\n")
		}, "it is mounted on /srv: nothing is installed on a disk in use", false},
		{"files of somebody", func(s *fakeSystem) { write(s.T, filepath.Join(s.root, "photo"), "") }, "files that no installation of tofa made", false},
		{"system of another disk", func(s *fakeSystem) {
			s.installed()
			record := filepath.Join(s.root, systemFile)
			write(s.T, record, strings.Replace(readText(s.T, record), s.known["disk.root_uuid"], uuid, 1))
		}, "files that no installation of tofa made", false},
		{"device that changed", func(s *fakeSystem) { write(s.T, filepath.Join(s.fake, "swapped"), "") }, "is not its partition any more", false},
		{"key that nobody uses", func(s *fakeSystem) { s.options["authorized_keys"] = otherKey }, "could not enter it any more", false},
		{"installation that goes on", func(s *fakeSystem) {
			file, err := os.Create(systemTarget() + ".lock")
			s.check(err)
			s.check(unix.Flock(int(file.Fd()), unix.LOCK_EX))
			s.Cleanup(func() { s.check(file.Close()) })
		}, "still going on", false},
		{"no network", func(s *fakeSystem) { s.check(os.RemoveAll(s.path("network"))) }, "no configuration of systemd-networkd", true},
		{"other release", func(s *fakeSystem) { write(s.T, filepath.Join(s.fake, "release"), "forky\n") }, "gives another release than trixie", true},
		{"no bootloader", func(s *fakeSystem) { write(s.T, filepath.Join(s.fake, "no-removable"), "") }, "BOOTX64.EFI is missing", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newFakeSystem(t)
			tt.spoil(s)
			s.forgetLog()
			before, err := os.ReadDir(s.root)
			s.check(err)
			if found, err := s.read(nil); tt.late != (err == nil) || !tt.late && !strings.Contains(err.Error(), tt.want) {
				t.Errorf("read: got %+v (%v), want %q", found, err, tt.want)
			}
			if _, err := s.install(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("write: got %v, want %q", err, tt.want)
			}
			if strings.Contains(readText(t, mountInfo), systemTarget()) {
				t.Error("something is still mounted")
			}
			after, err := os.ReadDir(s.root)
			s.check(err)
			if !strings.Contains(s.log(), "debootstrap") && len(before) != len(after) {
				t.Errorf("got %v, want %v as before", after, before)
			}
			if slices.Contains([]string{"other release", "no bootloader"}, tt.name) != strings.Contains(s.log(), "debootstrap") {
				t.Errorf("got %s", s.log())
			}
		})
	}
}

func TestOneInstallationAtATime(t *testing.T) {
	newFakeSystem(t)
	unlock, err := lockInstallation()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockInstallation(); err == nil || !strings.Contains(err.Error(), "still going on") {
		t.Errorf("got %v, want an error", err)
	}
	unlock()
	if unlock, err = lockInstallation(); err != nil {
		t.Fatal(err)
	}
	unlock()
}

func TestSystemWithoutItsDeclaration(t *testing.T) {
	s := newFakeSystem(t)
	made := s.installed()
	if found, err := (System{}).ReadKnown("/", debian, nil, s.with(made)); err != nil || found != nil {
		t.Errorf("live system: got %+v (%v), want nothing", found, err)
	}
	s.start()
	if found, err := (System{}).ReadKnown("/", debian, nil, s.with(made)); err != nil || found.Attributes[systemID] != made[systemID] {
		t.Errorf("installed system: got %+v (%v), want the system", found, err)
	}
	if _, err := (System{}).ReadKnown(t.TempDir(), debian, s.wanted(), s.known); err == nil {
		t.Error("a system is read under a directory")
	}
	s.live()
	if _, err := (System{}).WriteKnown(t.TempDir(), s.wanted(), s.known); err == nil {
		t.Error("a system is installed under a directory")
	}
}

func TestNetworkFilesOfTheLiveSystem(t *testing.T) {
	s := newFakeSystem(t)
	given := s.path("given")
	s.check(os.Mkdir(given, 0o755))
	write(t, filepath.Join(given, "80-live.network"), "hidden")
	write(t, filepath.Join(given, "71-default.network"), "[Network]\nAddress=10.0.0.5/24\n")
	write(t, filepath.Join(given, "10-bond.netdev"), "[NetDev]\n")
	write(t, filepath.Join(given, "notes.txt"), "")
	networkDirs = []string{given, s.path("network")}
	files, err := networkFiles()
	if err != nil || len(files) != 3 || files["etc/systemd/network/80-live.network"] != "[Match]\nType=ether\n" || !strings.Contains(files["etc/systemd/network/71-default.network"], "10.0.0.5") {
		t.Errorf("got %v (%v), want the three files that count", files, err)
	}
}

func TestReasonOf(t *testing.T) {
	for text, want := range map[string]string{
		"I: Retrieving\nE: Invalid Release signature\n":     "E: Invalid Release signature",
		"Get:1 a\nE: not signed\nE: again\nReading lists\n": "E: not signed\nE: again",
		strings.Repeat("line\n", 20) + "\nno space\n":       strings.Repeat("line\n", 9) + "no space",
		"": "",
	} {
		if got := reasonOf(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestRestartRunsTheInstalledSystem(t *testing.T) {
	s := newFakeSystem(t)
	made := s.installed()
	s.forgetLog()
	restart := func() error { return System{}.Restart("/", s.with(made)) }
	s.check(restart())
	s.unmounted()
	if log := s.log(); !strings.HasSuffix(log, "systemd-run --quiet --collect --on-active=2 --timer-property=AccuracySec=100ms systemctl reboot\n") || !strings.Contains(log, "ro,noload") {
		t.Errorf("got %s, want a restart once the system was read", log)
	}
	refused := func(name, want string, spoil func()) {
		t.Helper()
		s.forgetLog()
		spoil()
		if err := restart(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", name, err, want)
		}
		if log := s.log(); strings.Contains(log, "systemd-run") {
			t.Errorf("%s: the machine restarts: %s", name, log)
		}
	}
	id := made[systemID]
	refused("another system", "does not have the system of the state", func() { made[systemID] = "other" })
	refused("no system", "does not have the system of the state", func() { delete(made, systemID) })
	made[systemID] = id
	unfinished := filepath.Join(s.root, unfinishedFile)
	refused("not finished", "does not have the system of the state", func() { write(t, unfinished, "") })
	s.check(os.Remove(unfinished))
	broken := filepath.Join(s.fake, "fail.systemd-run")
	write(t, broken, "")
	if err := restart(); err == nil || !strings.Contains(err.Error(), "systemd-run is broken") {
		t.Errorf("got %v, want the error of the program", err)
	}
	s.check(os.Remove(broken))
	unlock, err := lockInstallation()
	s.check(err)
	refused("installation under way", "still going on", func() {})
	unlock()
	table := s.known["disk.table_uuid"]
	refused("another disk", "are not those that the type disk made", func() { s.known["disk.table_uuid"] = "other" })
	s.known["disk.table_uuid"] = table
	if err := (System{}).Restart(t.TempDir(), s.with(made)); err == nil {
		t.Error("a machine is restarted from a directory")
	}
	refused("installed system", "does not run the live system", s.start)
}

func TestLiveSystemThatIsStartedAgain(t *testing.T) {
	s := newFakeSystem(t)
	made := s.installed()
	made[isRunning] = "true"
	s.forgetLog()
	for name, wanted := range map[string]*Object{"declared": s.wanted(), "in the state only": nil} {
		if found, err := (System{}).ReadKnown("/", debian, wanted, s.with(made)); err == nil || !strings.Contains(err.Error(), "started again") {
			t.Errorf("%s: got %+v (%v), want an error", name, found, err)
		}
	}
	if log := s.log(); log != "" {
		t.Errorf("got %s, want nothing done", log)
	}
}

func TestNothingElseIsManagedOnTheLiveSystem(t *testing.T) {
	s := newFakeSystem(t)
	for kind, refused := range map[any]bool{File{}: true, Service{}: true, Command{}: true, Disk{}: false, System{}: false} {
		if err := CheckLasting("/", kind); (err != nil) != refused {
			t.Errorf("%T: got %v, want refused: %v", kind, err, refused)
		}
	}
	if err := CheckLasting(t.TempDir(), File{}); err != nil {
		t.Error(err)
	}
	s.start()
	if err := CheckLasting("/", File{}); err != nil {
		t.Errorf("installed system: %v", err)
	}
}
