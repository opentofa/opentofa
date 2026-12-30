// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const (
	fakeSize   = 4 * gibibyte
	liveMounts = "28 34 0:25 / /run rw shared:5 - tmpfs tmpfs rw\n" +
		"29 28 11:0 / /run/live/medium ro - iso9660 /dev/sr0 ro\n" +
		"30 28 7:0 / /run/live/image ro shared:7 - squashfs /dev/loop0 ro\n" +
		"31 28 0:26 / /run/live/memory rw - tmpfs tofa-live rw\n" +
		"34 1 0:27 / / rw - overlay overlay rw,lowerdir=/run/live/image,upperdir=/run/live/memory/changes,workdir=/run/live/memory/work\n"
	installedMounts = "34 1 8:3 / / rw - ext4 /dev/vda3 rw\n"
)

// fakeDisk is a machine whose only disk is a plain file. The programs that change it
// are scripts, which only write to it and keep what they were given.
type fakeDisk struct {
	*testing.T
	dir, fake string
	image     string
	name      string
	busy      bool
}

func newFakeDisk(t *testing.T) *fakeDisk {
	t.Helper()
	d := &fakeDisk{T: t, dir: t.TempDir()}
	d.image, d.name = d.path("dev/vda"), d.path("by-id/one")
	names, nodes, swap, marker, info, sys, claim, table, patience := diskNames, deviceNodes, swaps, liveMarker, mountInfo, sysOf, claimDevice, readTable, lockPatience
	t.Cleanup(func() {
		diskNames, deviceNodes, swaps, liveMarker, mountInfo, sysOf, claimDevice, readTable, lockPatience = names, nodes, swap, marker, info, sys, claim, table, patience
	})
	diskNames, deviceNodes, swaps, liveMarker, mountInfo = []string{d.path("by-id")}, d.path("dev"), d.path("swaps"), d.path("live"), d.path("mountinfo")
	lockPatience = 200 * time.Millisecond
	for _, name := range []string{"by-id", "dev", "live"} {
		d.check(os.MkdirAll(d.path(name), 0o755))
	}
	d.check(os.WriteFile(d.image, nil, 0o600))
	d.check(os.Truncate(d.image, fakeSize))
	d.check(os.Symlink("../dev/vda", d.name))
	d.system("vda", map[string]string{"dev": "8:0", "ro": "0", "serial": "ONE"})
	write(t, swaps, "Filename Type Size Used Priority\n")
	d.live()
	sysOf = func(file *os.File) (string, error) {
		target, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", file.Fd()))
		if node := filepath.Base(target); node != "vda" {
			return d.path("sys/vda/" + node), err
		}
		return d.path("sys/vda"), err
	}
	claimDevice = func(file *os.File, flags int) (*os.File, error) {
		if d.busy {
			return nil, unix.EBUSY
		}
		return reopen(file, flags|unix.O_EXCL)
	}
	readTable = func(*os.File) error { d.readTable(); return nil }
	d.fake = fakeCommands(t, map[string]string{
		"udevadm": `echo "udevadm $1" >>"$FAKE/log"` + "\n",
		"lsblk":   `cat "$FAKE/type"` + "\n",
		"blkid":   `for path; do :; done; cat "$FAKE/blkid.${path##*/}" 2>/dev/null || exit 2` + "\n",
		"sfdisk": `echo "sfdisk $*" >>"$FAKE/log"; cat >"$FAKE/table"
echo table | dd of=/dev/fd/3 conv=notrunc status=none
{ echo PTTYPE=gpt; sed -n 's/label-id: /PTUUID=/p' "$FAKE/table"; } >"$FAKE/blkid.vda"` + "\n",
		"mkfs.vfat": fakeFormat + `id=$4; echo "TYPE=vfat
UUID=$(echo "$id" | cut -c1-4)-$(echo "$id" | cut -c5-8)" >>"$FAKE/blkid.$node"` + "\n",
		"mkfs.ext4": fakeFormat + `echo "TYPE=ext4
UUID=$4" >>"$FAKE/blkid.$node"` + "\n",
	})
	write(t, filepath.Join(d.fake, "type"), "disk\n")
	return d
}

const fakeFormat = `[ ! -e "$FAKE/broken" ] || { echo "no space" >&2; exit 1; }
node=$(basename "$(readlink /dev/fd/3)"); echo "${0##*/} $* on $node" >>"$FAKE/log"; `

func (d *fakeDisk) path(name string) string { return filepath.Join(d.dir, name) }

func (d *fakeDisk) check(err error) {
	d.Helper()
	if err != nil {
		d.Fatal(err)
	}
}

func (d *fakeDisk) live()      { write(d.T, mountInfo, liveMounts) }
func (d *fakeDisk) installed() { write(d.T, mountInfo, installedMounts) }

// system writes what the kernel tells of a device.
func (d *fakeDisk) system(name string, values map[string]string) {
	d.Helper()
	d.check(os.MkdirAll(d.path("sys/"+name+"/holders"), 0o755))
	for attribute, value := range values {
		write(d.T, d.path("sys/"+name+"/"+attribute), value+"\n")
	}
}

var tableLine = regexp.MustCompile(`start=(\d+)MiB, size=(\d+)MiB, type=\S+, uuid=(\S+), name=(\S+)`)

// readTable has the kernel know the partitions of the table, if the disk has one.
func (d *fakeDisk) readTable() {
	d.Helper()
	before, err := filepath.Glob(d.path("sys/vda/vda*"))
	d.check(err)
	for _, one := range before {
		d.check(os.RemoveAll(one))
	}
	if d.bytes(0, 1)[0] == 0 {
		return
	}
	text, err := os.ReadFile(filepath.Join(d.fake, "table"))
	d.check(err)
	for i, line := range tableLine.FindAllStringSubmatch(string(text), -1) {
		var start, size int64
		_, err := fmt.Sscan(line[1]+" "+line[2], &start, &size)
		d.check(err)
		d.partition(i+1, start*mebibyte, size*mebibyte)
		write(d.T, filepath.Join(d.fake, fmt.Sprintf("blkid.vda%d", i+1)), "PART_ENTRY_UUID="+line[3]+"\nPART_ENTRY_NAME="+line[4]+"\n")
	}
}

func (d *fakeDisk) partition(number int, start, size int64) {
	d.Helper()
	node := fmt.Sprintf("vda%d", number)
	d.system("vda/"+node, map[string]string{"dev": fmt.Sprintf("8:%d", number), "partition": fmt.Sprint(number), "start": fmt.Sprint(start / 512), "size": fmt.Sprint(size / 512)})
	write(d.T, d.path("dev/"+node), "")
}

// put writes bytes at a position of the disk.
func (d *fakeDisk) put(at int64, text string) {
	d.Helper()
	file, err := os.OpenFile(d.image, os.O_WRONLY, 0)
	d.check(err)
	_, err = file.WriteAt([]byte(text), at)
	d.check(err)
	d.check(file.Close())
}

func (d *fakeDisk) bytes(at, size int64) []byte {
	d.Helper()
	file, err := os.Open(d.image)
	d.check(err)
	text := make([]byte, size)
	_, err = file.ReadAt(text, at)
	d.check(err)
	d.check(file.Close())
	return text
}

// photos puts a file system of somebody on the disk.
func (d *fakeDisk) photos() {
	d.Helper()
	d.put(1024, "photos")
	write(d.T, filepath.Join(d.fake, "blkid.vda"), "LABEL=my\\ photos\nTYPE=ext4\n")
}

func (d *fakeDisk) log() string {
	text, _ := os.ReadFile(filepath.Join(d.fake, "log"))
	return string(text)
}

func (d *fakeDisk) wanted(erase string) *Object {
	arguments := map[string]string{"device": d.name}
	if erase != "" {
		arguments["erase"] = erase
	}
	return Disk{}.Object(arguments)
}

func (d *fakeDisk) read(erase string, known map[string]string) (*Object, error) {
	return Disk{}.ReadKnown("/", d.name, d.wanted(erase), known)
}

func (d *fakeDisk) write(erase string) (map[string]string, error) {
	return Disk{}.WriteKnown("/", d.wanted(erase), nil)
}

var offered = regexp.MustCompile(`erase = "([0-9a-f]{32})"`)

// agreement returns the fingerprint that the refusal shows.
func (d *fakeDisk) agreement() string {
	d.Helper()
	_, err := d.read("", nil)
	if err == nil {
		d.Fatal("the disk is not refused")
	}
	found := offered.FindStringSubmatch(err.Error())
	if found == nil {
		d.Fatalf("got %v, want a fingerprint", err)
	}
	return found[1]
}

// refused checks that neither the reading nor the writing accepts the disk, and that
// it stays as it is.
func (d *fakeDisk) refused(erase, want string) {
	d.Helper()
	before, log := d.bytes(0, mebibyte), d.log()
	if object, err := d.read(erase, nil); err == nil || !strings.Contains(err.Error(), want) {
		d.Errorf("read: got %+v (%v), want %q", object, err, want)
	}
	if _, err := d.write(erase); err == nil || !strings.Contains(err.Error(), want) {
		d.Errorf("write: got %v, want %q", err, want)
	}
	if !bytes.Equal(before, d.bytes(0, mebibyte)) || d.log() != log {
		d.Errorf("the disk was changed: %s", d.log())
	}
}

func TestDiskIsPreparedOnce(t *testing.T) {
	d := newFakeDisk(t)
	if object, err := d.read("", nil); err != nil || object != nil {
		t.Fatalf("got %+v (%v), want an empty disk", object, err)
	}
	known, err := d.write("")
	if err != nil {
		t.Fatal(err)
	}
	if len(known) != 6 {
		t.Errorf("got %v, want 6 identifiers", known)
	}
	for _, want := range []string{"--no-reread", "mkfs.vfat -F 32 -i " + strings.ReplaceAll(known["esp_uuid"], "-", "") + " /dev/fd/3 on vda2", "mkfs.ext4 -q -F -U " + known["root_uuid"] + " /dev/fd/3 on vda3\nudevadm settle\n"} {
		if !strings.Contains(d.log(), want) {
			t.Errorf("got %s, want %q", d.log(), want)
		}
	}
	same := func(where string) {
		t.Helper()
		object, err := d.read("", known)
		if err != nil || !object.Satisfies(d.wanted("")) || object.Loses() != "" {
			t.Fatalf("%s: got %+v (%v), want the disk that was made", where, object, err)
		}
		for name, value := range known {
			if object.Attributes[name] != value {
				t.Errorf("%s: %s is %q, want %q", where, name, object.Attributes[name], value)
			}
		}
	}
	same("live system")
	d.refused("", "it is not empty")

	d.installed()
	same("installed system")
	d.refused("", "does not run the live system")
	// A difference is told, and never repaired.
	root := filepath.Join(d.fake, "blkid.vda3")
	write(t, root, strings.Replace(readText(t, root), "UUID="+known["root_uuid"], "UUID=other", 1))
	object, err := d.read("", known)
	if err != nil || object.Attributes["root_uuid"] != "other" || !object.Satisfies(d.wanted("")) {
		t.Errorf("got %+v (%v), want another file system and nothing to do", object, err)
	}
	d.live()
	if object, err := d.read("", known); err == nil || !strings.Contains(err.Error(), "it is not empty") {
		t.Errorf("got %+v (%v), want another disk on the live system", object, err)
	}
	d.installed()
	write(t, filepath.Join(d.fake, "blkid.vda"), "PTTYPE=gpt\nPTUUID=other\n")
	if object, err := d.read(strings.Repeat("0", 32), known); err == nil || !strings.Contains(err.Error(), "not the disk that was prepared") {
		t.Errorf("got %+v (%v), want an error", object, err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestDiskIsErasedAsAgreed(t *testing.T) {
	d := newFakeDisk(t)
	d.photos()
	d.partition(1, 2*gibibyte, 512*mebibyte)
	d.put(2*gibibyte, "old")
	d.refused("", `(4G, ext4 "my photos", partition 1: 512M)`)
	d.refused(strings.Repeat("0", 32), "the fingerprint of another content")
	agreed := d.agreement()
	object, err := d.read(agreed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := `4G, ext4 "my photos", partition 1: 512M`; object.Loses() != want || object.Satisfies(d.wanted(agreed)) {
		t.Errorf("got %+v, want a disk to erase with %s", object, want)
	}
	if _, err := d.write(agreed); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(d.bytes(0, 16), []byte("table\n")) || d.bytes(1024, 1)[0] != 0 || d.bytes(2*gibibyte, 1)[0] != 0 {
		t.Error("the former content is still there")
	}
	// The agreement only held for what was erased.
	d.refused(agreed, "the fingerprint of another content")
}

func TestDiskThatIsRefused(t *testing.T) {
	tests := []struct {
		name  string
		spoil func(d *fakeDisk)
		want  string
	}{
		{"installed system", (*fakeDisk).installed, "does not run the live system"},
		{"partition", func(d *fakeDisk) { write(d.T, d.path("sys/vda/partition"), "1\n") }, "it is a partition"},
		{"another kind", func(d *fakeDisk) { write(d.T, filepath.Join(d.fake, "type"), "raid1\n") }, `of the type "raid1"`},
		{"read-only", func(d *fakeDisk) { write(d.T, d.path("sys/vda/ro"), "1\n") }, "read-only"},
		{"held", func(d *fakeDisk) { write(d.T, d.path("sys/vda/holders/dm-0"), "") }, "dm-0 holds it"},
		{"held partition", func(d *fakeDisk) {
			d.partition(1, gibibyte, gibibyte)
			write(d.T, d.path("sys/vda/vda1/holders/md0"), "")
		}, "md0 holds it"},
		{"mounted", func(d *fakeDisk) { write(d.T, mountInfo, liveMounts+"40 34 8:0 / /srv rw - ext4 /dev/vda rw\n") }, "mounted on /srv"},
		{"mounted partition", func(d *fakeDisk) {
			d.partition(1, gibibyte, gibibyte)
			write(d.T, mountInfo, liveMounts+"40 34 8:1 / /srv rw - ext4 /dev/vda1 rw\n")
		}, "mounted on /srv"},
		{"swap", func(d *fakeDisk) { write(d.T, swaps, "Filename Type\n"+d.image+" partition 1 0 -2\n") }, "used as swap"},
		{"used by something else", func(d *fakeDisk) { d.busy = true }, "something uses it"},
		{"absent", func(d *fakeDisk) { d.check(os.Remove(d.name)) }, "there is no such disk"},
		{"too small", func(d *fakeDisk) { d.check(os.Truncate(d.image, gibibyte)) }, "too small"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, full := range []bool{false, true} {
				d := newFakeDisk(t)
				agreed := ""
				if full {
					d.photos()
					agreed = d.agreement()
				}
				tt.spoil(d)
				d.refused(agreed, tt.want)
			}
		})
	}
}

func TestDiskIsNotEmpty(t *testing.T) {
	size := int64(fakeSize)
	for name, spoil := range map[string]func(d *fakeDisk){
		"first byte":      func(d *fakeDisk) { d.put(0, "x") },
		"near the start":  func(d *fakeDisk) { d.put(edge-1, "x") },
		"near the end":    func(d *fakeDisk) { d.put(size-edge+mebibyte, "x") },
		"last byte":       func(d *fakeDisk) { d.put(size-1, "x") },
		"in the middle":   func(d *fakeDisk) { d.put(size/2+5*mebibyte, strings.Repeat("x", 2*mebibyte)) },
		"copy of an ext4": func(d *fakeDisk) { d.put(128*mebibyte+1024+mebibyte, "x") },
		"partition":       func(d *fakeDisk) { d.partition(1, gibibyte, gibibyte) },
		"signature":       func(d *fakeDisk) { write(d.T, filepath.Join(d.fake, "blkid.vda"), "TYPE=zfs_member\n") },
	} {
		t.Run(name, func(t *testing.T) {
			d := newFakeDisk(t)
			spoil(d)
			d.refused("", "it is not empty")
		})
	}
}

func TestDiskFingerprint(t *testing.T) {
	d := newFakeDisk(t)
	d.photos()
	d.partition(1, gibibyte+300*mebibyte, gibibyte)
	seen := map[string]string{d.agreement(): "before"}
	if again := d.agreement(); seen[again] == "" {
		t.Error("the same content has two fingerprints")
	}
	for _, step := range []struct {
		name   string
		change func()
	}{
		{"start", func() { d.put(5000, "x") }},
		{"end", func() { d.put(fakeSize-1, "x") }},
		{"start of the partition", func() { d.put(gibibyte+300*mebibyte+1000, "x") }},
		{"end of the partition", func() { d.put(2*gibibyte+300*mebibyte-1, "x") }},
		{"size of the partition", func() { d.partition(1, gibibyte+300*mebibyte, 512*mebibyte) }},
		{"small partition", func() { d.partition(2, mebibyte, 4*mebibyte) }},
		{"size of the small partition", func() { d.partition(2, mebibyte, 5*mebibyte) }},
		{"another disk", func() { write(t, d.path("sys/vda/serial"), "TWO\n") }},
		{"another name", func() {
			d.name = d.path("by-id/two")
			d.check(os.Symlink("../dev/vda", d.name))
		}},
	} {
		step.change()
		agreed := d.agreement()
		if other := seen[agreed]; other != "" {
			t.Errorf("%s: got the fingerprint of: %s", step.name, other)
		}
		seen[agreed] = step.name
	}
}

func TestDiskThatChangesBeforeTheWrite(t *testing.T) {
	d := newFakeDisk(t)
	if object, err := d.read("", nil); err != nil || object != nil {
		t.Fatalf("got %+v (%v), want an empty disk", object, err)
	}
	d.photos()
	if _, err := d.write(""); err == nil || !strings.Contains(err.Error(), "it is not empty") {
		t.Errorf("got %v, want an error", err)
	}
	agreed := d.agreement()
	d.put(3000, "more")
	if _, err := d.write(agreed); err == nil || !strings.Contains(err.Error(), "another content") || !bytes.Equal(d.bytes(3000, 4), []byte("more")) || d.log() != "" {
		t.Errorf("got %v, want an error and no change", err)
	}
}

func TestDiskThatIsNotFinished(t *testing.T) {
	d := newFakeDisk(t)
	d.photos()
	agreed := d.agreement()
	write(t, filepath.Join(d.fake, "broken"), "")
	if _, err := d.write(agreed); err == nil || !strings.Contains(err.Error(), "is not finished, and what it held is lost: mkfs.vfat") {
		t.Fatalf("got %v, want the error of the program", err)
	}
	d.refused(agreed, `partition 2: 512M named "tofa-esp"`)
	d.check(os.Remove(filepath.Join(d.fake, "broken")))
	if _, err := d.write(d.agreement()); err != nil {
		t.Error(err)
	}
}

func TestDiskWhosePartitionIsReplaced(t *testing.T) {
	d := newFakeDisk(t)
	before := sysOf
	sysOf = func(file *os.File) (string, error) {
		sys, err := before(file)
		return strings.Replace(sys, "vda2", "other", 1), err
	}
	if _, err := d.write(""); err == nil || !strings.Contains(err.Error(), "vda2 is no longer a partition of this disk") || strings.Contains(d.log(), "mkfs") {
		t.Errorf("got %v and %s, want no file system", err, d.log())
	}
}

func TestDiskThatAnotherProgramLocks(t *testing.T) {
	d := newFakeDisk(t)
	file, err := os.Open(d.image)
	d.check(err)
	d.check(unix.Flock(int(file.Fd()), unix.LOCK_EX))
	d.refused("", "another program is changing it")
	d.check(file.Close())
	if _, err := d.write(""); err != nil {
		t.Error(err)
	}
}

func TestLiveSystem(t *testing.T) {
	d := newFakeDisk(t)
	want := func(name string, want bool) {
		t.Helper()
		if live, err := onLiveSystem(); err != nil || live != want {
			t.Errorf("%s: got %v (%v), want %v", name, live, err, want)
		}
	}
	want("live system", true)
	for name, change := range map[string][2]string{
		"another image":      {"lowerdir=/run/live/image", "lowerdir=/run/live/rootfs"},
		"changes on a disk":  {"upperdir=/run/live/memory/changes", "upperdir=/srv/changes"},
		"memory on a disk":   {"- tmpfs tofa-live", "- ext4 /dev/vda1"},
		"another root":       {"- overlay overlay", "- ext4 /dev/vda1"},
		"image that changes": {"- squashfs", "- ext4"},
		"no medium":          {"/run/live/medium", "/run/live/other"},
		"medium on a disk":   {"- iso9660", "- ext4"},
	} {
		write(t, mountInfo, strings.Replace(liveMounts, change[0], change[1], 1))
		want(name, false)
	}
	write(t, mountInfo, liveMounts+"50 34 8:1 / / rw - ext4 /dev/vda1 rw\n")
	want("another root over it", false)
	d.installed()
	want("installed system with the directory", false)
	d.live()
	d.check(os.Remove(liveMarker))
	want("without the directory", false)
}

func TestZones(t *testing.T) {
	for _, size := range []int64{512, mebibyte, 40 * mebibyte, fakeSize + 512, 20 << 40} {
		list := zones(size, []kernelPartition{{start: 63 * 512, size: 100 * mebibyte}})
		var total, last int64
		last = -1
		for _, one := range list {
			if one.start <= last || one.end <= one.start || one.end > size || one.start%blockSize != 0 {
				t.Fatalf("%d: got %+v after %d", size, one, last)
			}
			total, last = total+one.end-one.start, one.end
		}
		if list[0].start != 0 || last != size {
			t.Errorf("%d: got %+v to %d, want both ends", size, list[0], last)
		}
		if most := int64(2*edge + 2*mebibyte + (sampleCount+18)*(sampleSize+blockSize)); total > most {
			t.Errorf("%d: %d bytes are read, more than %d", size, total, most)
		}
		for i := 1; i < len(list); i++ {
			if gap := list[i].start - list[i-1].end; gap > size/sampleCount+blockSize {
				t.Errorf("%d: nothing is read during %d bytes", size, gap)
			}
		}
	}
}
