// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// What the kernel tells of the disks. The tests have plain files instead.
var (
	deviceNodes = "/dev"
	swaps       = "/proc/swaps"
	liveMarker  = "/run/tofa-live"

	// sysOf returns the directory of the kernel about an open device.
	sysOf = func(file *os.File) (string, error) {
		info, err := file.Stat()
		if err != nil {
			return "", err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || info.Mode()&fs.ModeDevice == 0 || info.Mode()&fs.ModeCharDevice != 0 {
			return "", errors.New("it is not a disk")
		}
		return filepath.EvalSymlinks(fmt.Sprintf("/sys/dev/block/%d:%d", unix.Major(stat.Rdev), unix.Minor(stat.Rdev)))
	}
	// claimDevice opens again a device that nothing else uses. The kernel then refuses
	// to mount it, or to give it to a volume, until it is closed; so does it for its
	// partitions.
	claimDevice = func(file *os.File, flags int) (*os.File, error) { return reopen(file, flags|unix.O_EXCL) }
	// readTable has the kernel read the partitions of a claimed disk again.
	readTable = func(file *os.File) error { return unix.IoctlSetInt(int(file.Fd()), unix.BLKRRPART, 0) }
)

// rootKind is the type of a partition with the root of a system, which depends on the
// processor.
var rootKind = map[string]string{
	"amd64": "4F68BCE3-E8CD-4DB1-96E7-FBCAF984B709",
	"arm64": "B921B045-1DF0-41C3-AF44-4C6F280D3FAE",
}[runtime.GOARCH]

const (
	// edge is what is read at each end of a disk, and partEdge at each end of a
	// partition.
	edge     = 16 * mebibyte
	partEdge = mebibyte
	// Between them, samples of sampleSize are read at the same distance from each other.
	sampleCount = 2048
	sampleSize  = 64 << 10
	// blockSize is the alignment of what is read without the cache of the kernel.
	blockSize = 4096
	// chunk is the size of one read or write.
	chunk = mebibyte
)

// lockPatience is how long to wait for a program that locks the disk.
var lockPatience = 15 * time.Second

// device is an open disk.
type device struct {
	// name is the one that is declared, and node the one of the kernel, as sda.
	name, node string
	file       *os.File
	sys        string
	size       int64
}

// kernelPartition is a partition that the kernel knows.
type kernelPartition struct {
	node, sys   string
	start, size int64
}

func (d *device) refuse(format string, arguments ...any) error {
	return fmt.Errorf("%s is refused: %w", d.name, fmt.Errorf(format, arguments...))
}

// openDisk opens a whole disk.
func openDisk(root, name string) (*device, error) {
	d := &device{name: name}
	if root != "/" {
		return nil, d.refuse("a disk is only managed on a running system")
	}
	if problem := checkDevice(name); problem != "" {
		return nil, d.refuse("%s", problem)
	}
	var err error
	if d.file, err = os.Open(name); errors.Is(err, fs.ErrNotExist) {
		return nil, d.refuse("there is no such disk")
	} else if err != nil {
		return nil, err
	}
	if err := d.identify(); err != nil {
		return nil, errors.Join(err, d.file.Close())
	}
	return d, nil
}

// identify finds what the kernel tells of the open device.
func (d *device) identify() (err error) {
	if d.sys, err = sysOf(d.file); err != nil {
		return d.refuse("%w", err)
	}
	d.node = nodeOf(d.sys)
	if exists(d.sys, "partition") {
		return d.refuse("it is a partition, and not a whole disk")
	}
	kind, err := output("/", "lsblk", "--nodeps", "--noheadings", "--output", "TYPE", d.path())
	if err != nil {
		return err
	}
	if kind = strings.TrimSpace(kind); kind != "disk" {
		return d.refuse("it is not a disk, but of the type %q", kind)
	}
	d.size, err = d.file.Seek(0, 2)
	return err
}

// nodeOf returns the name of a device below /dev.
func nodeOf(sys string) string { return strings.ReplaceAll(filepath.Base(sys), "!", "/") }

func (d *device) path() string { return filepath.Join(deviceNodes, d.node) }

func exists(elements ...string) bool {
	_, err := os.Lstat(filepath.Join(elements...))
	return err == nil
}

// attribute returns what the kernel tells of a device, empty when it does not.
func attribute(sys, name string) string {
	text, _ := os.ReadFile(filepath.Join(sys, name))
	return strings.TrimSpace(string(text))
}

// partitions returns the partitions that the kernel knows, by position.
func (d *device) partitions() ([]kernelPartition, error) {
	entries, err := os.ReadDir(d.sys)
	if err != nil {
		return nil, err
	}
	var list []kernelPartition
	for _, entry := range entries {
		sys := filepath.Join(d.sys, entry.Name())
		if !exists(sys, "partition") {
			continue
		}
		start, startErr := strconv.ParseInt(attribute(sys, "start"), 10, 64)
		size, sizeErr := strconv.ParseInt(attribute(sys, "size"), 10, 64)
		if err := errors.Join(startErr, sizeErr); err != nil {
			return nil, err
		}
		// The kernel counts sectors of 512 bytes, whatever those of the disk are.
		list = append(list, kernelPartition{node: nodeOf(sys), sys: sys, start: start * 512, size: size * 512})
	}
	slices.SortFunc(list, func(a, b kernelPartition) int { return int(min(1, max(-1, a.start-b.start))) })
	return list, nil
}

// lock keeps the disk from the programs that lock it before they work on it, such as
// udev, which reads the table again by itself.
func (d *device) lock(how int) error {
	for deadline := time.Now().Add(lockPatience); ; time.Sleep(100 * time.Millisecond) {
		err := unix.Flock(int(d.file.Fd()), how|unix.LOCK_NB)
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return err
		}
		if time.Now().After(deadline) {
			return d.refuse("another program is changing it")
		}
	}
}

// claim opens the disk again so that nothing else can start to use it, or tells what
// uses it already.
func (d *device) claim(flags int) (*os.File, error) {
	if attribute(d.sys, "ro") != "0" {
		return nil, d.refuse("it is read-only")
	}
	if err := d.unused(); err != nil {
		return nil, err
	}
	claimed, err := claimDevice(d.file, flags)
	if errors.Is(err, unix.EBUSY) {
		return nil, d.refuse("something uses it, and whatever is agreed, a disk in use is never erased")
	}
	return claimed, err
}

// unused refuses a disk in use. The kernel has the last word, when the disk is claimed,
// but does not tell what uses it.
func (d *device) unused() error {
	use, err := d.use()
	if err != nil || use == "" {
		return err
	}
	return d.refuse("%s: whatever is agreed, a disk in use is never erased", use)
}

// use tells what uses the disk or one of its partitions, empty for nothing.
func (d *device) use() (string, error) {
	partitions, err := d.partitions()
	if err != nil {
		return "", err
	}
	numbers := map[string]bool{}
	for _, sys := range append([]string{d.sys}, systemDirectories(partitions)...) {
		numbers[attribute(sys, "dev")] = true
		holders, err := os.ReadDir(filepath.Join(sys, "holders"))
		if err != nil {
			return "", err
		}
		if len(holders) > 0 {
			return holders[0].Name() + " holds it, which is LVM, RAID, encryption or the like", nil
		}
	}
	mounts, err := os.ReadFile(mountInfo)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(mounts)) {
		if fields := strings.Fields(line); len(fields) > 4 && numbers[fields[2]] {
			return "it is mounted on " + fields[4], nil
		}
	}
	used, err := os.ReadFile(swaps)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	nodes := []string{d.path()}
	for _, one := range partitions {
		nodes = append(nodes, filepath.Join(deviceNodes, one.node))
	}
	for line := range strings.Lines(string(used)) {
		if fields := strings.Fields(line); len(fields) > 0 && slices.Contains(nodes, fields[0]) {
			return fields[0] + " is used as swap", nil
		}
	}
	return "", nil
}

func systemDirectories(partitions []kernelPartition) []string {
	var list []string
	for _, one := range partitions {
		list = append(list, one.sys)
	}
	return list
}

// zone is a part of a disk, in bytes.
type zone struct{ start, end int64 }

// zones returns what is read of a disk: its ends, those of its partitions, samples at a
// regular distance, and the places where some file systems keep a copy of their
// first block. They are sorted and apart from each other.
func zones(size int64, partitions []kernelPartition) []zone {
	list := []zone{{0, edge}, {size - edge, size}}
	for _, one := range partitions {
		list = append(list, zone{one.start, one.start + partEdge}, zone{one.start + one.size - partEdge, one.start + one.size})
	}
	for i := range int64(sampleCount) {
		// Not size * i, which could be too large a number.
		start := size/sampleCount*i + size%sampleCount*i/sampleCount
		list = append(list, zone{start, start + sampleSize})
	}
	const group = 128 * mebibyte
	for _, copied := range []int64{group, 3 * group, 5 * group, 7 * group, 9 * group, 25 * group, 27 * group, 64 * mebibyte, 256 * gibibyte} {
		// Most of the partitions, whose table may be lost, start after 1M.
		list = append(list, zone{copied, copied + sampleSize}, zone{copied + mebibyte, copied + mebibyte + sampleSize})
	}
	return apart(list, size)
}

// apart sorts zones, aligns them for the disk, and merges those that touch.
func apart(list []zone, size int64) []zone {
	slices.SortFunc(list, func(a, b zone) int { return int(min(1, max(-1, a.start-b.start))) })
	var merged []zone
	for _, one := range list {
		one.start = max(0, one.start) / blockSize * blockSize
		one.end = min(size, (one.end+blockSize-1)/blockSize*blockSize)
		if one.start >= one.end {
			continue
		}
		if last := len(merged) - 1; last >= 0 && one.start <= merged[last].end {
			merged[last].end = max(merged[last].end, one.end)
			continue
		}
		merged = append(merged, one)
	}
	return merged
}

// content is what was read of a disk that is not empty.
type content struct {
	fingerprint string
	partitions  []kernelPartition
	// first is the position of the first byte that is not zero, negative without any.
	first int64
}

// look reads the disk, and returns nil when it is empty. The fingerprint only fits this
// content, on this disk, under this name.
func (d *device) look() (*content, error) {
	partitions, err := d.partitions()
	if err != nil {
		return nil, err
	}
	sum := sha256.New()
	_, _ = fmt.Fprintf(sum, "%q %d", d.name, d.size)
	for _, name := range []string{"serial", "wwid", "device/serial", "device/wwid"} {
		_, _ = fmt.Fprintf(sum, " %q", attribute(d.sys, name))
	}
	for _, one := range partitions {
		_, _ = fmt.Fprintf(sum, " %d+%d", one.start, one.size)
	}
	found := &content{partitions: partitions}
	if found.first, err = d.read(sum, zones(d.size, partitions)); err != nil {
		return nil, fmt.Errorf("%s cannot be read, so nothing tells what it holds: %w", d.name, err)
	}
	if found.first < 0 && len(partitions) == 0 {
		signature, err := probe(d.path())
		if err != nil || signature == nil {
			return nil, err
		}
	}
	found.fingerprint = hex.EncodeToString(sum.Sum(nil)[:16])
	return found, nil
}

// read adds zones to a sum, and returns the position of the first byte that is not
// zero. It reads the disk itself, and not what the kernel remembers of it.
func (d *device) read(sum hash.Hash, list []zone) (first int64, err error) {
	direct, err := reopen(d.file, unix.O_RDONLY|unix.O_DIRECT)
	if errors.Is(err, unix.EINVAL) {
		direct, err = reopen(d.file, unix.O_RDONLY)
	}
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, direct.Close()) }()
	first = -1
	buffer, zeros := make([]byte, chunk+blockSize), make([]byte, chunk)
	buffer = buffer[blockSize-int(uintptr(unsafe.Pointer(&buffer[0]))%blockSize):][:chunk]
	for _, one := range list {
		for at := one.start; at < one.end; at += chunk {
			part := buffer[:min(chunk, one.end-at)]
			if _, err := direct.ReadAt(part, at); err != nil {
				return 0, err
			}
			_, _ = fmt.Fprintf(sum, " %d:", at)
			sum.Write(part)
			if first < 0 && !bytes.Equal(part, zeros[:len(part)]) {
				first = at + int64(bytes.IndexFunc(part, func(r rune) bool { return r != 0 }))
			}
		}
	}
	return first, nil
}

// reopen opens the very same device again, whatever its name is now.
func reopen(file *os.File, flags int) (*os.File, error) {
	return os.OpenFile(fmt.Sprintf("/proc/self/fd/%d", file.Fd()), flags, 0)
}

// probe returns what blkid reads on a device, nil when it recognises nothing.
func probe(path string) (map[string]string, error) {
	text, err := output("/", "blkid", "--probe", "--output", "export", path)
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 2:
		return nil, nil
	case errors.As(err, &exit) && exit.ExitCode() == 8:
		return map[string]string{"TYPE": "several signatures"}, nil
	case err != nil:
		return nil, err
	}
	values := map[string]string{}
	for line := range strings.Lines(text) {
		if name, value, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "="); ok {
			values[name] = strings.ReplaceAll(value, `\`, "")
		}
	}
	return values, nil
}

// maxDescribed is the number of partitions that a description has.
const maxDescribed = 16

// describe tells in a few words what a disk holds.
func (d *device) describe(found *content) (string, error) {
	values, err := probe(d.path())
	if err != nil {
		return "", err
	}
	text := sizeText(d.size)
	if table := values["PTTYPE"]; table != "" {
		text += ", " + shown(table) + " table"
	}
	if signature := signatureText(values); signature != "" {
		text += "," + signature
	}
	for i, one := range found.partitions {
		if i == maxDescribed {
			text += fmt.Sprintf(", and %d other partitions", len(found.partitions)-i)
			break
		}
		values, err := probe(filepath.Join(deviceNodes, one.node))
		if err != nil {
			return "", err
		}
		text += fmt.Sprintf(", partition %s: %s%s", attribute(one.sys, "partition"), sizeText(one.size), signatureText(values))
		if name := values["PART_ENTRY_NAME"]; name != "" {
			text += " named " + strconv.Quote(name)
		}
	}
	if len(values) == 0 && len(found.partitions) == 0 {
		text += ", data that nothing recognises, which starts at " + sizeText(found.first)
	}
	return text, nil
}

func signatureText(values map[string]string) string {
	text := ""
	if kind := values["TYPE"]; kind != "" {
		text = " " + shown(kind)
	}
	if label := values["LABEL"]; label != "" {
		text += " " + strconv.Quote(label)
	}
	return text
}

// shown quotes a word of a disk if it is not a plain one.
func shown(word string) string {
	if quoted := strconv.QuoteToASCII(word); quoted != `"`+word+`"` {
		return quoted
	}
	return word
}

// absent is the identifier of what is no longer there.
const absent = "none"

// identifiers returns those of the disk for each one that is known.
func (d *device) identifiers(known map[string]string) (map[string]string, error) {
	values, err := probe(d.path())
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	for name := range known {
		if name == tableUUID || strings.HasSuffix(name, "_partuuid") || strings.HasSuffix(name, "_uuid") {
			found[name] = absent
		}
	}
	if table := values["PTUUID"]; table != "" {
		found[tableUUID] = strings.ToLower(table)
	}
	partitions, err := d.partitions()
	if err != nil {
		return nil, err
	}
	for _, one := range partitions {
		if values, err = probe(filepath.Join(deviceNodes, one.node)); err != nil {
			return nil, err
		}
		uuid := strings.ToLower(values["PART_ENTRY_UUID"])
		for _, role := range []string{"bios", "esp", "root", "data"} {
			if uuid == "" || known[partUUID(role)] != uuid {
				continue
			}
			found[partUUID(role)] = uuid
			if known[fileSystemUUID(role)] != "" && values["UUID"] != "" {
				found[fileSystemUUID(role)] = values["UUID"]
			}
		}
	}
	return found, nil
}

// ReadKnown returns the disk that was prepared, nil for an empty one, and one that has
// the attribute Erases when its content can be erased as it was agreed. All the
// rest is an error: the plan then stops.
func (Disk) ReadKnown(root, name string, wanted *Object, known map[string]string) (_ *Object, err error) {
	d, err := openDisk(root, name)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, d.file.Close()) }()
	live, err := onLiveSystem()
	if err != nil {
		return nil, err
	}
	if table := known[tableUUID]; table != "" {
		found, err := d.identifiers(known)
		if err != nil {
			return nil, err
		}
		same := true
		for name, value := range found {
			same = same && known[name] == value
		}
		// An installed system tells the differences, which nothing repairs.
		if same || !live && found[tableUUID] == table {
			found["device"], found[prepared] = name, "true"
			return &Object{Attributes: found}, nil
		}
		if !live {
			return nil, d.refuse("it is not the disk that was prepared: its table has the identifier %s, and not %s. Nothing is prepared from an installed system. To stop managing it: tofa state rm", found[tableUUID], table)
		}
	}
	if !live {
		return nil, d.refuseInstalled()
	}
	if err := d.lock(unix.LOCK_SH); err != nil {
		return nil, err
	}
	claimed, err := d.claim(unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, claimed.Close()) }()
	options := (Disk{}).Object(nil).Options
	if wanted != nil {
		options = wanted.Options
	}
	found, err := d.agreed(options)
	if err != nil || found == nil {
		return nil, err
	}
	text, err := d.describe(found)
	if err != nil {
		return nil, err
	}
	return &Object{Attributes: map[string]string{"device": name, prepared: "false", Erases: text, fingerprint: found.fingerprint}}, nil
}

func (d *device) refuseInstalled() error {
	return d.refuse("the machine does not run the live system of tofa, and a disk is never prepared from an installed system")
}

// agreed returns what the disk holds, nil when it is empty. It is an error when the
// options do not have its fingerprint, or do not fit the disk.
func (d *device) agreed(options map[string]string) (*content, error) {
	if _, err := layout(d.size, options); err != nil {
		return nil, d.refuse("%w", err)
	}
	found, err := d.look()
	if err != nil || found == nil || found.fingerprint == options["erase"] {
		return found, err
	}
	text, err := d.describe(found)
	if err != nil {
		return nil, err
	}
	why := ""
	if options["erase"] != "" {
		why = ", and erase is the fingerprint of another content: this one may have changed since"
	}
	return nil, d.refuse("it is not empty%s (%s). To erase it for good, set erase = %q, which only holds for this content", why, text, found.fingerprint)
}

// WriteKnown makes the table and the file systems of a disk. All that the reading
// refuses is refused again, on a disk that nothing else can start to use until its
// former content is gone. It returns the identifiers of what it made.
func (Disk) WriteKnown(root string, object *Object, _ map[string]string) (_ map[string]string, err error) {
	d, err := openDisk(root, object.Attributes["device"])
	if err != nil {
		return nil, err
	}
	defer func() {
		// The lock ends with the file. Only then does udev name the partitions, which
		// what comes next may need: the disk is made, even if that takes too long.
		if err = errors.Join(err, d.file.Close()); err == nil {
			_, _ = output(root, "udevadm", "settle", "--timeout=30")
		}
	}()
	if live, err := onLiveSystem(); err != nil {
		return nil, err
	} else if !live {
		return nil, d.refuseInstalled()
	}
	if err := d.lock(unix.LOCK_EX); err != nil {
		return nil, err
	}
	claimed, err := d.claim(unix.O_RDWR)
	if err != nil {
		return nil, err
	}
	closeClaim := func() error {
		file := claimed
		if claimed = nil; file == nil {
			return nil
		}
		return file.Close()
	}
	defer func() { err = errors.Join(err, closeClaim()) }()
	list, err := layout(d.size, object.Options)
	if err != nil {
		return nil, d.refuse("%w", err)
	}
	known, script := identify(list)
	found, err := d.agreed(object.Options)
	if err != nil {
		return nil, err
	}

	// From here on, the former content is lost.
	unfinished := func(err error) error {
		return fmt.Errorf("%s is not finished, and what it held is lost: %w. The next plan tells what is there now, and asks for another agreement unless it is empty", d.name, err)
	}
	if err := d.clear(claimed, found, list); err != nil {
		return nil, unfinished(err)
	}
	if err := readTable(claimed); err != nil {
		return nil, unfinished(err)
	}
	if _, err := runOn(d.file, d.file, script, "sfdisk", "--quiet", "--no-reread", "--no-tell-kernel", "--wipe", "never", "--wipe-partitions", "never", "--label", "gpt"); err != nil {
		return nil, unfinished(err)
	}
	if err := errors.Join(claimed.Sync(), readTable(claimed)); err != nil {
		return nil, unfinished(err)
	}
	partitions, err := d.partitions()
	if err != nil {
		return nil, unfinished(err)
	}
	same := func(want partition, got kernelPartition) bool {
		return want.start == got.start && want.size == got.size
	}
	if !slices.EqualFunc(list, partitions, same) {
		return nil, unfinished(fmt.Errorf("its partitions are not those that were asked for: %+v", partitions))
	}
	// The programs claim each partition by themselves, which this claim forbids.
	if err := closeClaim(); err != nil {
		return nil, unfinished(err)
	}
	for i, one := range list {
		if err := d.format(partitions[i], one.role, known); err != nil {
			return nil, unfinished(err)
		}
	}
	if err := d.file.Sync(); err != nil {
		return nil, unfinished(err)
	}
	return known, nil
}

// clear puts zeros where the disk and its partitions, former and new, have what makes
// them recognised.
func (d *device) clear(claimed *os.File, found *content, list []partition) error {
	cleared := []zone{{0, edge}, {d.size - edge, d.size}}
	both := func(start, size int64) {
		cleared = append(cleared, zone{start, start + partEdge}, zone{start + size - partEdge, start + size})
	}
	if found != nil {
		for _, one := range found.partitions {
			both(one.start, one.size)
		}
	}
	for _, one := range list {
		both(one.start, one.size)
	}
	zeros := make([]byte, chunk)
	for _, one := range apart(cleared, d.size) {
		for at := one.start; at < one.end; at += chunk {
			if _, err := claimed.WriteAt(zeros[:min(chunk, one.end-at)], at); err != nil {
				return err
			}
		}
	}
	return claimed.Sync()
}

// identify chooses the identifiers of a disk, and returns the table that has them.
func identify(list []partition) (known map[string]string, script string) {
	known = map[string]string{tableUUID: newUUID()}
	text := "label: gpt\nlabel-id: " + known[tableUUID] + "\n"
	for _, one := range list {
		known[partUUID(one.role)] = newUUID()
		text += fmt.Sprintf("start=%dMiB, size=%dMiB, type=%s, uuid=%s, name=tofa-%s\n", one.start/mebibyte, one.size/mebibyte, one.kind, known[partUUID(one.role)], one.role)
		switch one.role {
		case "bios":
		case "esp":
			id := strings.ToUpper(hex.EncodeToString(randomBytes(4)))
			known[fileSystemUUID(one.role)] = id[:4] + "-" + id[4:]
		default:
			known[fileSystemUUID(one.role)] = newUUID()
		}
	}
	return known, text
}

func randomBytes(count int) []byte {
	random := make([]byte, count)
	// It never fails.
	_, _ = rand.Read(random)
	return random
}

func newUUID() string {
	random := randomBytes(16)
	random[6], random[8] = random[6]&0x0f|0x40, random[8]&0x3f|0x80
	text := hex.EncodeToString(random)
	return strings.Join([]string{text[:8], text[8:12], text[12:16], text[16:20], text[20:]}, "-")
}

// format makes the file system of a partition, if it has one.
func (d *device) format(one kernelPartition, role string, known map[string]string) (err error) {
	id := known[fileSystemUUID(role)]
	if id == "" {
		return nil
	}
	file, err := os.OpenFile(filepath.Join(deviceNodes, one.node), os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	// The name may be the one of another disk by now, but not the open file.
	if sys, err := sysOf(file); err != nil || sys != one.sys {
		return errors.Join(err, fmt.Errorf("%s is no longer a partition of this disk", one.node))
	}
	if role == "esp" {
		_, err = runOn(file, d.file, "", "mkfs.vfat", "-F", "32", "-i", strings.ReplaceAll(id, "-", ""))
	} else {
		_, err = runOn(file, d.file, "", "mkfs.ext4", "-q", "-F", "-U", id)
	}
	return errors.Join(err, file.Sync())
}

// runOn runs a program on an open device, which is its last argument. The program keeps
// the lock of the disk, even if the agent is stopped before it ends.
func runOn(file, locked *os.File, input, name string, arguments ...string) (string, error) {
	command := exec.CommandContext(context.Background(), name, append(slices.Clone(arguments), "/dev/fd/3")...)
	command.Stdin = strings.NewReader(input)
	command.ExtraFiles = []*os.File{file, locked}
	return outputOfCommand(command)
}

// onLiveSystem tells whether the machine runs the live system that installs others. Its
// root is an image that is never changed, under a layer in memory, that its
// initramfs mounted from its medium: an installed system starts from a disk, and has
// none of it, whatever files were copied there.
func onLiveSystem() (bool, error) {
	text, err := os.ReadFile(mountInfo)
	if err != nil {
		return false, err
	}
	type mounted struct{ kind, options string }
	mounts := map[string]mounted{}
	for line := range strings.Lines(string(text)) {
		before, after, ok := strings.Cut(line, " - ")
		where, what := strings.Fields(before), strings.Fields(after)
		if ok && len(where) > 4 && len(what) > 2 {
			// The last one hides the others.
			mounts[where[4]] = mounted{kind: what[0], options: what[2]}
		}
	}
	options := strings.Split(mounts["/"].options, ",")
	info, err := os.Stat(liveMarker)
	return err == nil && info.IsDir() &&
		mounts["/"].kind == "overlay" &&
		slices.Contains(options, "lowerdir=/run/live/image") && slices.Contains(options, "upperdir=/run/live/memory/changes") &&
		mounts["/run/live/image"].kind == "squashfs" && mounts["/run/live/memory"].kind == "tmpfs" &&
		mounts["/run/live/medium"].kind == "iso9660", nil
}
