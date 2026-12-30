// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Where the live system and an installed one have what the type system reads. The tests
// have other directories.
var (
	installedRoot = "/"
	kernelLine    = "/proc/cmdline"
	firmwareTable = "/sys/firmware/efi"
	// networkDirs are those of the network of the live system: the files of the last
	// ones hide those of the same name.
	networkDirs = []string{"/run/systemd/network", "/etc/systemd/network"}

	// threadMounts are the mounts that the current thread sees.
	threadMounts = "/proc/thread-self/mountinfo"

	// apartFromMounts runs a function whose mounts nothing else sees: a service of the live system
	// would keep them. They end with the function, or with the agent.
	apartFromMounts = func(call func() error) error {
		result := make(chan error)
		go func() {
			// The thread is never given back: it ends with this function.
			runtime.LockOSThread()
			err := unix.Unshare(unix.CLONE_NEWNS)
			if err == nil {
				err = unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, "")
			}
			if err == nil {
				err = call()
			}
			result <- err
		}()
		return <-result
	}

	// confine has a program, and all that it starts, end with the agent: nothing goes on
	// writing on a disk that another apply installs.
	confine = func(command *exec.Cmd) {
		command.SysProcAttr = &syscall.SysProcAttr{Cloneflags: unix.CLONE_NEWPID, Pdeathsig: unix.SIGKILL}
	}
)

const (
	// systemFile tells, on an installed system, that its installation is finished.
	systemFile = "etc/tofa/system.json"
	// unfinishedFile is there from the first change of an installation to the last one.
	unfinishedFile = ".tofa-unfinished"
)

// systemTarget returns the directory of the live system where the new one is mounted.
func systemTarget() string { return filepath.Join(liveMarker, "system") }

var consoleOption = regexp.MustCompile(`^console=[A-Za-z0-9,]+$`)

// ReadKnown returns the installed system, whether it runs or the live system does, nil
// when nothing is installed yet. All that is not the system that tofa installed is an
// error: the plan then stops.
func (System) ReadKnown(root, _ string, wanted *Object, known map[string]string) (found *Object, err error) {
	if root != "/" {
		return nil, errors.New("a system is only installed from a machine that runs the live system")
	}
	live, err := onLiveSystem()
	if err != nil {
		return nil, err
	}
	if !live {
		return readRunning(wanted, known)
	}
	if known[isRunning] == "true" {
		return nil, errLiveAgain
	}
	disk := neededFrom("disk", known)
	if wanted == nil || len(disk) == 0 {
		return nil, nil
	}
	if err := checkAccepted(wanted.Options["authorized_keys"]); err != nil {
		return nil, err
	}
	unlock, err := lockInstallation()
	if err != nil {
		return nil, err
	}
	defer unlock()
	d, parts, err := openPrepared(wanted.Attributes["disk"], disk)
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.file.Close() }()
	err = apartFromMounts(func() error {
		found, err = d.readInstalled(parts["root"], wanted, known, disk)
		return err
	})
	return found, err
}

// errLiveAgain reports a live system where the installed one had already been started.
var errLiveAgain = errors.New("the live system was started again, and the state has an installed system that already ran: nothing is installed again by itself. " +
	"Remove the medium of the live system and restart the machine. To start the installed system from here, use tofa state rm for the system only, then apply. " +
	"To install it again and lose what the disk holds, use tofa state rm for the system and the disk, then set erase")

// Restart has the live system restart the machine, once it has checked that the known system is
// there and finished.
func (System) Restart(root string, known map[string]string) error {
	if live, err := onLiveSystem(); err != nil {
		return err
	} else if root != "/" || !live {
		return errors.New("the machine does not run the live system of tofa: it is not restarted")
	}
	unlock, err := lockInstallation()
	if err != nil {
		return err
	}
	defer unlock()
	disk := neededFrom("disk", known)
	d, parts, err := openPrepared(known["disk"], disk)
	if err != nil {
		return err
	}
	defer func() { _ = d.file.Close() }()
	err = apartFromMounts(func() (err error) {
		target := systemTarget()
		if err := d.mount(parts["root"], target, "ext4", "ro,noload"); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, release(target)) }()
		record, err := d.examine(target, disk)
		if err == nil && (record == nil || known[systemID] == "" || record.ID != known[systemID]) {
			err = d.refuse("it does not have the system of the state: the machine is not restarted")
		}
		return err
	})
	if err != nil {
		return err
	}
	// The answer and the end of the connection come first.
	_, err = output("/", "systemd-run", "--quiet", "--collect", "--on-active=2", "--timer-property=AccuracySec=100ms", "systemctl", "reboot")
	return err
}

// readInstalled returns the system that is on a partition, nil when there is none or
// when its installation is not finished.
func (d *device) readInstalled(root kernelPartition, wanted *Object, known, disk map[string]string) (_ *Object, err error) {
	target := systemTarget()
	// Without its journal, which would change the partition.
	if err := d.mount(root, target, "ext4", "ro,noload"); err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, release(target)) }()
	record, err := d.examine(target, disk)
	if err != nil || record == nil {
		return nil, err
	}
	// The result of its installation may not have reached the state.
	if record.ID != known[systemID] && record.Given != sumOfOptions(wanted.Options) {
		return nil, d.refuseFinished()
	}
	return foundSystem(target, wanted.Attributes["disk"], record.ID, disk[fileSystemUUID("root")], false)
}

func (d *device) refuseFinished() error {
	return d.refuse("it already has a system whose installation is finished, and that is not the one of the state. Nothing is installed over it: to lose it, prepare the disk again")
}

func foundSystem(root, disk, id, rootUUID string, runs bool) (*Object, error) {
	found := map[string]string{distribution: debian, isRunning: strconv.FormatBool(runs), "disk": disk, systemID: id, fileSystemUUID("root"): rootUUID, hostKey: absent}
	text, err := readUnder(root, systemHostKey+".pub")
	if err == nil {
		found[hostKey], err = fingerprintOfKey(string(text))
	}
	return &Object{Attributes: found}, ignoreMissing(err)
}

// readUnder reads a file of a system, whose links cannot lead out of it.
func readUnder(root, name string) ([]byte, error) {
	directory, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	return directory.ReadFile(name)
}

// readRunning returns the running system, if it is the one that was installed.
func readRunning(wanted *Object, known map[string]string) (*Object, error) {
	const never = "a system is never installed from another one"
	id := known[systemID]
	if id == "" {
		return nil, errors.New("the machine does not run the live system of tofa, and " + never)
	}
	record, err := readRecord(installedRoot)
	if err != nil {
		return nil, err
	}
	if record == nil || record.ID != id || exists(installedRoot, unfinishedFile) {
		return nil, errors.New("the running system is not the one that was installed, and " + never + ". To stop managing it: tofa state rm")
	}
	name := known["disk"]
	if wanted != nil {
		name = wanted.Attributes["disk"]
	}
	d, err := openDisk("/", name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.file.Close() }()
	number, err := mountedNumber("/")
	if err != nil {
		return nil, err
	}
	partitions, err := d.partitions()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(partitions, func(one kernelPartition) bool { return attribute(one.sys, "dev") == number })
	if i < 0 {
		return nil, d.refuse("the running system is not on this disk, and %s", never)
	}
	values, err := probe(filepath.Join(deviceNodes, partitions[i].node))
	if err != nil {
		return nil, err
	}
	return foundSystem(installedRoot, name, id, cmp.Or(values["UUID"], absent), true)
}

// mountedNumber returns the number of the device that is mounted on a path, empty when
// there is none.
func mountedNumber(path string) (string, error) {
	text, err := os.ReadFile(threadMounts)
	number := ""
	for line := range strings.Lines(string(text)) {
		// The last one hides the others.
		if fields := strings.Fields(line); len(fields) > 4 && fields[4] == path {
			number = fields[2]
		}
	}
	return number, err
}

// readRecord returns what a finished installation left on a system, nil without any.
func readRecord(root string) (*systemRecord, error) {
	text, err := readUnder(root, systemFile)
	if err != nil {
		return nil, ignoreMissing(err)
	}
	record := &systemRecord{}
	if err := json.Unmarshal(text, record); err != nil || record.ID == "" {
		return nil, fmt.Errorf("/%s is damaged: nothing tells which system it is", systemFile)
	}
	return record, nil
}

// neededFrom returns what is known of the object of another type.
func neededFrom(typeName string, known map[string]string) map[string]string {
	needed := map[string]string{}
	for name, value := range known {
		if inner, ok := strings.CutPrefix(name, NeededName(typeName, "")); ok {
			needed[inner] = value
		}
	}
	return needed
}

// checkAccepted refuses keys that do not let in who is there now.
func checkAccepted(list string) error {
	text, err := os.ReadFile(filepath.Join(liveMarker, "authorized_keys"))
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(text)) {
		key := bareKey(line)
		if key != "" && slices.ContainsFunc(strings.Split(list, ","), func(one string) bool { return bareKey(one) == key }) {
			return nil
		}
	}
	return errors.New("the live system accepts none of the authorized_keys: whoever installs the machine could not enter it any more. Add the key that is used now")
}

// lockInstallation refuses to go on during an installation, which an agent finishes
// even when nobody listens to it any more.
func lockInstallation() (unlock func(), err error) {
	file, err := os.OpenFile(systemTarget()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			err = errors.New("an installation is still going on there, which another command started: try again in a few minutes")
		}
		return nil, err
	}
	return func() { _ = file.Close() }, nil
}

// openPrepared opens a disk and returns its partitions by role, once they are those that
// the type disk made and nothing uses them.
func openPrepared(name string, disk map[string]string) (_ *device, parts map[string]kernelPartition, err error) {
	d, err := openDisk("/", name)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			_ = d.file.Close()
		}
	}()
	found, err := d.identifiers(disk)
	if err != nil {
		return nil, nil, err
	}
	for _, needed := range []string{tableUUID, partUUID("root"), fileSystemUUID("root"), partUUID("esp"), fileSystemUUID("esp")} {
		if disk[needed] == "" || disk[needed] == absent || found[needed] != disk[needed] {
			return nil, nil, d.refuse("its partitions are not those that the type disk made and that the state has: %s is %q instead of %q. Nothing is installed there", needed, found[needed], disk[needed])
		}
	}
	use, err := d.use()
	if err != nil {
		return nil, nil, err
	}
	if use != "" {
		return nil, nil, d.refuse("%s: nothing is installed on a disk in use", use)
	}
	partitions, err := d.partitions()
	if err != nil {
		return nil, nil, err
	}
	parts = map[string]kernelPartition{}
	for _, one := range partitions {
		values, err := probe(filepath.Join(deviceNodes, one.node))
		if err != nil {
			return nil, nil, err
		}
		for _, role := range []string{"esp", "root"} {
			if strings.ToLower(values["PART_ENTRY_UUID"]) == disk[partUUID(role)] {
				parts[role] = one
			}
		}
	}
	if len(parts) != 2 {
		return nil, nil, d.refuse("its partitions changed while they were read")
	}
	return d, parts, nil
}

// mount mounts a partition of the disk on a directory.
func (d *device) mount(one kernelPartition, on, kind, options string) error {
	if err := os.MkdirAll(on, 0o755); err != nil {
		return err
	}
	if _, err := output("/", "mount", "--types", kind, "--options", options, "--", filepath.Join(deviceNodes, one.node), on); err != nil {
		return err
	}
	// The name may be the one of another disk by now.
	number, err := mountedNumber(on)
	if want := attribute(one.sys, "dev"); err != nil || number != want {
		return errors.Join(err, release(on), d.refuse("%s is not its partition any more: %q is mounted instead of %q", one.node, number, want))
	}
	return nil
}

// release unmounts what is mounted on a directory and below.
func release(target string) error {
	number, err := mountedNumber(target)
	if err != nil || number == "" {
		return err
	}
	_, err = output("/", "umount", "--recursive", "--", target)
	return err
}

// examine tells what a mounted partition has: a finished system, or nil when it is empty
// or when an installation was not finished. Anything else is an error.
func (d *device) examine(target string, disk map[string]string) (*systemRecord, error) {
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, err
	}
	if exists(target, unfinishedFile) || !slices.ContainsFunc(entries, func(one fs.DirEntry) bool { return one.Name() != "lost+found" }) {
		return nil, nil
	}
	record, err := readRecord(target)
	if err != nil {
		return nil, d.refuse("%w", err)
	}
	if record == nil || record.Root != disk[fileSystemUUID("root")] {
		return nil, d.refuse("the partition of the system has files that no installation of tofa made there. Nothing is installed over them")
	}
	return record, nil
}

// installation is a system that is being installed.
type installation struct {
	target  string
	root    *os.Root
	options map[string]string
	disk    map[string]string
	device  *device
}

// WriteKnown installs a system on the partitions that the type disk made, which are
// checked again. It never formats, and starts again an installation that was not
// finished. It returns what recognises the system.
func (System) WriteKnown(root string, object *Object, known map[string]string) (_ map[string]string, err error) {
	if live, err := onLiveSystem(); err != nil {
		return nil, err
	} else if root != "/" || !live {
		return nil, errors.New("the machine does not run the live system of tofa, and a system is never installed from another one")
	}
	if runtime.GOARCH != "amd64" {
		return nil, errors.New("a system is only installed on an amd64 machine")
	}
	disk := neededFrom("disk", known)
	if len(disk) == 0 {
		return nil, fmt.Errorf("the state has no resource that prepared %s: nothing is installed there", object.Attributes["disk"])
	}
	if err := checkAccepted(object.Options["authorized_keys"]); err != nil {
		return nil, err
	}
	network, err := networkFiles()
	if err != nil {
		return nil, err
	}
	unlock, err := lockInstallation()
	if err != nil {
		return nil, err
	}
	defer unlock()
	d, parts, err := openPrepared(object.Attributes["disk"], disk)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, d.file.Close()) }()
	i := &installation{target: systemTarget(), options: object.Options, disk: disk, device: d}
	var made map[string]string
	err = apartFromMounts(func() error {
		made, err = i.start(parts, network)
		return err
	})
	return made, err
}

// start mounts the partitions and installs the system, unless there is one.
func (i *installation) start(parts map[string]kernelPartition, network map[string]string) (_ map[string]string, err error) {
	d, target := i.device, i.target
	if err := d.mount(parts["root"], target, "ext4", "rw"); err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, release(target)) }()
	if record, err := d.examine(target, i.disk); err != nil {
		return nil, err
	} else if record != nil {
		return nil, d.refuseFinished()
	}
	if i.root, err = os.OpenRoot(target); err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, i.root.Close()) }()
	made, err := i.install(parts["esp"], network)
	if err != nil {
		return nil, fmt.Errorf("the installation on %s is not finished, and the next apply starts it again: %w", d.name, err)
	}
	return made, nil
}

func (i *installation) install(esp kernelPartition, network map[string]string) (map[string]string, error) {
	if err := i.clear(); err != nil {
		return nil, err
	}
	for _, step := range []func() error{
		i.bootstrap,
		func() error { return i.device.mount(esp, filepath.Join(i.target, "boot/efi"), "vfat", "umask=0077") },
		i.prepare,
		i.addPackages,
		func() error { return i.configure(network) },
		i.addBootloader,
		i.clean,
	} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return i.finish()
}

// clear removes what a former installation left. The mark of an unfinished one is
// written first: from then on, nothing takes this partition for a finished system.
func (i *installation) clear() error {
	if err := i.write(unfinishedFile, "tofa installs a system here.\n", 0o600); err != nil {
		return err
	}
	if err := i.sync(); err != nil {
		return err
	}
	entries, err := os.ReadDir(i.target)
	if err != nil {
		return err
	}
	for _, one := range entries {
		if one.Name() == unfinishedFile || one.Name() == "lost+found" {
			continue
		}
		if err := i.root.RemoveAll(one.Name()); err != nil {
			return err
		}
	}
	return nil
}

// write writes a file of the new system. Its links cannot lead to the live one.
func (i *installation) write(name, content string, mode fs.FileMode) error {
	if err := i.root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	if err := i.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := i.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	return errors.Join(err, file.Chmod(mode), file.Sync(), file.Close())
}

func (i *installation) sync() error {
	directory, err := os.Open(i.target)
	if err != nil {
		return err
	}
	return errors.Join(unix.Syncfs(int(directory.Fd())), directory.Close())
}

// run runs a program that may take long, and keeps the end of what it wrote for its
// error.
func (i *installation) run(input, name string, arguments ...string) error {
	command := exec.Command(name, arguments...)
	confine(command)
	if input != "" {
		command.Stdin = strings.NewReader(input)
	}
	var written bytes.Buffer
	command.Stdout, command.Stderr = &written, &written
	command.Env = append(os.Environ(), "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive", "WGETRC="+systemTarget()+".wgetrc")
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(name), err, reasonOf(written.String()))
	}
	return nil
}

// inside runs a program of the new system.
func (i *installation) inside(name string, arguments ...string) error {
	if err := i.run("", "chroot", append([]string{i.target, name}, arguments...)...); err != nil {
		return fmt.Errorf("%s, in the new system: %w", name, err)
	}
	return nil
}

// reasonOf returns what matters in the output of a program that failed: the errors, as
// apt and debootstrap show them, or its last lines.
func reasonOf(written string) string {
	var errs, last []string
	for line := range strings.Lines(written) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		last = append(last, line)
		if strings.HasPrefix(line, "E: ") {
			errs = append(errs, line)
		}
	}
	if len(errs) == 0 {
		errs = last
	}
	return strings.Join(errs[max(0, len(errs)-10):], "\n")
}

// bootstrap installs the essential packages. The signature is always checked, with the
// keys of Debian that the live system has.
func (i *installation) bootstrap() error {
	// It tries each download ten times by itself.
	if err := os.WriteFile(systemTarget()+".wgetrc", []byte("timeout = 20\ntries = 1\n"), 0o600); err != nil {
		return err
	}
	if err := i.run("", "debootstrap", "--variant=minbase", "--force-check-gpg", "--keyring="+debianKeyring, "--include=ca-certificates",
		debianSuite, i.target, i.options["mirror"]); err != nil {
		return err
	}
	// A mirror can give another release, which Debian signed too.
	text, err := i.root.ReadFile("usr/lib/os-release")
	if err != nil {
		return err
	}
	if !slices.Contains(strings.Fields(string(text)), "VERSION_CODENAME="+debianSuite) {
		return fmt.Errorf("the mirror %s gives another release than %s", i.options["mirror"], debianSuite)
	}
	return nil
}

// prepare gives the new system its files, and what the programs that run inside need.
func (i *installation) prepare() error {
	files := systemFiles(i.options, i.disk)
	// No service is started by the packages.
	files["usr/sbin/policy-rc.d"] = "#!/bin/sh\nexit 101\n"
	files["etc/apt/sources.list"] = ""
	for _, name := range slices.Sorted(maps.Keys(files)) {
		mode := fs.FileMode(0o644)
		if strings.HasPrefix(name, "usr/sbin/") {
			mode = 0o755
		}
		if err := i.write(name, files[name], mode); err != nil {
			return err
		}
	}
	for _, one := range [][]string{
		{"--types", "proc", "proc", "proc"},
		{"--rbind", "--make-rslave", "/sys", "sys"},
		{"--rbind", "--make-rslave", "/dev", "dev"},
		{"--types", "tmpfs", "--options", "mode=0755", "tmpfs", "run"},
	} {
		last := len(one) - 1
		if _, err := output("/", "mount", append(slices.Clone(one[:last]), filepath.Join(i.target, one[last]))...); err != nil {
			return err
		}
	}
	// The packages replace the file by a link to this one, which is in memory.
	names, err := os.ReadFile(resolvConf)
	if err != nil {
		return err
	}
	return i.write("run/systemd/resolve/stub-resolv.conf", string(names), 0o644)
}

// resolvConf has the name servers of the live system.
var resolvConf = "/etc/resolv.conf"

// addPackages installs the kernel, the network, the SSH server and the bootloaders, with
// the corrections of security, and the firmware that the live system has.
func (i *installation) addPackages() error {
	installed, err := apt{}.installed("/")
	if err != nil {
		return err
	}
	packages := slices.Clone(systemPackages)
	for _, name := range slices.Sorted(maps.Keys(installed)) {
		if strings.HasPrefix(name, "firmware-") {
			packages = append(packages, name)
		}
	}
	// The updates of GRUB then also change what a firmware without a boot entry starts.
	answers := "grub-efi-amd64 grub2/force_efi_extra_removable boolean true\n"
	if !exists(firmwareTable) {
		answers += "grub-efi-amd64 grub2/update_nvram boolean false\n"
	}
	if err := i.run(answers, "chroot", i.target, "debconf-set-selections"); err != nil {
		return err
	}
	options := []string{"--yes", "--quiet", "--no-install-recommends", "--option", "Acquire::Retries=3", "--option", "Acquire::http::Timeout=30", "--option", "Acquire::https::Timeout=30"}
	for _, arguments := range [][]string{
		// Without this option, a source whose signature is wrong is only a warning.
		{"--option", "APT::Update::Error-Mode=any", "update"},
		{"full-upgrade"},
		append([]string{"install"}, packages...),
	} {
		if err := i.inside("apt-get", append(slices.Clone(options), arguments...)...); err != nil {
			return err
		}
	}
	return nil
}

// networkFiles returns the configuration of the network of the live system, by name: the
// new one is then reached in the same way.
func networkFiles() (map[string]string, error) {
	files, usable := map[string]string{}, false
	for _, directory := range networkDirs {
		entries, err := os.ReadDir(directory)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, one := range entries {
			extension := filepath.Ext(one.Name())
			if !slices.Contains([]string{".network", ".netdev", ".link"}, extension) {
				continue
			}
			text, err := os.ReadFile(filepath.Join(directory, one.Name()))
			if err != nil {
				return nil, err
			}
			files["etc/systemd/network/"+one.Name()], usable = string(text), usable || extension == ".network"
		}
	}
	if !usable {
		return nil, errors.New("the live system has no configuration of systemd-networkd to give to the new one")
	}
	return files, nil
}

// configure makes the SSH key of the machine and lets the administrator in.
func (i *installation) configure(network map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(network)) {
		if err := i.write(name, network[name], 0o644); err != nil {
			return err
		}
	}
	keys, err := fs.Glob(i.root.FS(), "etc/ssh/ssh_host_*")
	if err != nil {
		return err
	}
	for _, name := range keys {
		if err := i.root.Remove(name); err != nil {
			return err
		}
	}
	if err := i.inside("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", i.options["hostname"], "-f", "/"+systemHostKey); err != nil {
		return err
	}
	if err := i.root.MkdirAll("root/.ssh", 0o700); err != nil {
		return err
	}
	if err := i.root.Chmod("root/.ssh", 0o700); err != nil {
		return err
	}
	var accepted []string
	for one := range strings.SplitSeq(i.options["authorized_keys"], ",") {
		// The end of the line of a file, for one.
		accepted = append(accepted, strings.TrimSpace(one))
	}
	if err := i.write("root/"+authorizedKeys, linesOf(accepted...), 0o600); err != nil {
		return err
	}
	return i.inside("systemctl", "--quiet", "enable", "ssh.service", "systemd-networkd.service", "systemd-resolved.service", "systemd-timesyncd.service")
}

// addBootloader installs GRUB for both firmwares, whichever started the live system. The
// console of the kernel is the one of the live system.
func (i *installation) addBootloader() error {
	line, err := os.ReadFile(kernelLine)
	if err != nil {
		return err
	}
	var consoles []string
	for word := range strings.FieldsSeq(string(line)) {
		if consoleOption.MatchString(word) {
			consoles = append(consoles, word)
		}
	}
	if err := i.write("etc/default/grub.d/tofa.cfg", "GRUB_CMDLINE_LINUX=\""+strings.Join(consoles, " ")+"\"\n", 0o644); err != nil {
		return err
	}
	if err := i.inside("grub-install", "--target=i386-pc", i.device.path()); err != nil {
		return err
	}
	arguments := []string{"--target=x86_64-efi", "--efi-directory=/boot/efi", "--bootloader-id=debian", "--uefi-secure-boot", "--force-extra-removable"}
	if !exists(firmwareTable) {
		arguments = append(arguments, "--no-nvram")
	}
	if err := i.inside("grub-install", arguments...); err != nil {
		return err
	}
	return i.inside("update-grub")
}

// clean removes what only the installation needed, and what each machine makes by itself.
func (i *installation) clean() error {
	if err := i.inside("apt-get", "clean"); err != nil {
		return err
	}
	for _, name := range []string{"usr/sbin/policy-rc.d", "etc/apt/sources.list", "etc/resolv.conf", "var/lib/dbus/machine-id"} {
		if err := i.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := i.root.Symlink("../run/systemd/resolve/stub-resolv.conf", "etc/resolv.conf"); err != nil {
		return err
	}
	return i.write("etc/machine-id", "", 0o444)
}

// finish checks what the start needs, then tells that the system is finished.
func (i *installation) finish() (map[string]string, error) {
	for _, pattern := range []string{"boot/vmlinuz-*", "boot/initrd.img-*", "boot/grub/grub.cfg", "boot/grub/i386-pc/core.img", "boot/efi/EFI/BOOT/BOOTX64.EFI", "boot/efi/EFI/debian/shimx64.efi"} {
		if found, err := fs.Glob(i.root.FS(), pattern); err != nil || len(found) == 0 {
			return nil, errors.Join(err, fmt.Errorf("/%s is missing: the system would not start", pattern))
		}
	}
	root := i.disk[fileSystemUUID("root")]
	made, err := foundSystem(i.target, i.device.name, newUUID(), root, false)
	if err != nil {
		return nil, err
	}
	if made.Attributes[hostKey] == absent {
		return nil, errors.New("the SSH server has no key")
	}
	record, err := json.Marshal(systemRecord{ID: made.Attributes[systemID], Root: root, Given: sumOfOptions(i.options)})
	if err != nil {
		return nil, err
	}
	if err := i.write(systemFile, string(record)+"\n", 0o644); err != nil {
		return nil, err
	}
	// All must be on the disk before the mark goes, the partition of UEFI too.
	if err := errors.Join(release(filepath.Join(i.target, "boot/efi")), i.sync()); err != nil {
		return nil, err
	}
	if err := i.root.Remove(unfinishedFile); err != nil {
		return nil, err
	}
	return made.Attributes, i.sync()
}
