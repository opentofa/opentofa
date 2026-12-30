// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Disk is a whole disk that the live system prepares for an installation: a GPT table
// that starts in BIOS and in UEFI, and its file systems. All that it holds is lost,
// so any doubt is an error, and no argument disables a check.
type Disk struct{}

// The attributes of a disk. Those that recognise it are its identifiers: tableUUID
// and, for each partition, the ones that partUUID and fileSystemUUID name.
const (
	prepared    = "prepared"
	fingerprint = "fingerprint"
	tableUUID   = "table_uuid"
)

// absent is the identifier of what is no longer there.
const absent = "none"

func partUUID(role string) string       { return role + "_partuuid" }
func fileSystemUUID(role string) string { return role + "_uuid" }

// diskNames are the directories of the names that stay the same when the machine
// restarts, or when a disk is added.
var diskNames = []string{"/dev/disk/by-id", "/dev/disk/by-path"}

var (
	partitionName    = regexp.MustCompile(`-part[0-9]+$`)
	validFingerprint = regexp.MustCompile(`^[0-9a-f]{32}$`)
	validSize        = regexp.MustCompile(`^([1-9][0-9]{0,5})([MGT])$`)
)

const (
	mebibyte = 1 << 20
	gibibyte = 1 << 30

	defaultESP = "512M"
	// minESP is the smallest FAT32 of a disk with sectors of 4096 bytes.
	minESP = 260 * mebibyte
	// minSystem is the smallest size of the other file systems.
	minSystem = gibibyte
)

// PreparesSystem tells that the live system prepares it.
func (Disk) PreparesSystem() {}

// Key returns the attribute that identifies a disk for the configuration.
func (Disk) Key() string { return "device" }

// Arguments returns the arguments of a disk.
func (Disk) Arguments() map[string]Argument {
	return map[string]Argument{
		"device": {Required: true, Check: checkDevice},
		"erase": {Option: true, Check: func(value string) string {
			if !validFingerprint.MatchString(value) {
				return "This is the fingerprint of the content to erase, as the plan shows it. Nothing else allows to erase a disk."
			}
			return ""
		}},
		"esp_size":  {Option: true, Check: checkSize(minESP)},
		"root_size": {Option: true, Check: checkSize(minSystem)},
	}
}

func checkDevice(value string) string {
	switch {
	case !slices.Contains(diskNames, filepath.Dir(value)) || filepath.Clean(value) != value:
		return "The name of a disk is directly in " + strings.Join(diskNames, " or in ") + ": the other names may be those of another disk after a restart."
	case partitionName.MatchString(value):
		return "This is a partition, and not a whole disk."
	}
	return ""
}

func checkSize(least int64) func(string) string {
	return func(value string) string {
		if size, err := parseSize(value); err != nil || size < least {
			return fmt.Sprintf("The size is a whole number of M, G or T, as in \"40G\", and at least %s.", sizeText(least))
		}
		return ""
	}
}

func parseSize(value string) (int64, error) {
	parts := validSize.FindStringSubmatch(value)
	if parts == nil {
		return 0, fmt.Errorf("%q is not a size", value)
	}
	number, err := strconv.ParseInt(parts[1], 10, 64)
	return number * map[string]int64{"M": mebibyte, "G": gibibyte, "T": 1024 * gibibyte}[parts[2]], err
}

// sizeText shows a size with one decimal at most.
func sizeText(size int64) string {
	value, unit := float64(size), 0
	for ; value >= 1024 && unit < 5; unit++ {
		value /= 1024
	}
	return strconv.FormatFloat(math.Floor(value*10)/10, 'f', -1, 64) + "BKMGTP"[unit:unit+1]
}

// Object returns the disk that the arguments describe.
func (Disk) Object(arguments map[string]string) *Object {
	return &Object{
		Attributes: map[string]string{"device": arguments["device"], prepared: "true"},
		Options:    copySet(arguments, map[string]string{"esp_size": defaultESP}, "erase", "esp_size", "root_size"),
	}
}

// Read returns a disk without anything to recognise it.
func (d Disk) Read(root, name string) (*Object, error) { return d.ReadKnown(root, name, nil, nil) }

// Write prepares a disk.
func (d Disk) Write(root string, object *Object) error {
	_, err := d.WriteKnown(root, object, nil)
	return err
}

// Removable is always false: a disk that is no longer declared keeps what it holds.
func (Disk) Removable(bool) bool { return false }

// Delete is not possible.
func (Disk) Delete(string, string) error { return errors.New("a disk is never erased by its removal") }

// partition is one that is made on a disk. Its start and its size are in bytes.
type partition struct {
	role, kind  string
	start, size int64
}

const (
	biosBootKind = "21686148-6449-6E6F-744E-656564454649"
	espKind      = "C12A7328-F81F-11D2-BA4B-00A0C93EC93B"
	linuxKind    = "0FC63DAF-8483-4772-8E79-3D69D8477DE4"
)

// layout returns the partitions of a disk of some size, or why they do not fit.
func layout(size int64, options map[string]string) ([]partition, error) {
	esp, err := parseSize(options["esp_size"])
	if err != nil {
		return nil, err
	}
	list := []partition{{role: "bios", kind: biosBootKind, start: mebibyte, size: mebibyte}, {role: "esp", kind: espKind, start: 2 * mebibyte, size: esp}}
	start := 2*mebibyte + esp
	// The end has the other copy of the table.
	end := (size/mebibyte - 1) * mebibyte
	if text := options["root_size"]; text != "" {
		root, err := parseSize(text)
		if err != nil {
			return nil, err
		}
		list = append(list, partition{role: "root", kind: rootKind, start: start, size: root})
		start += root
		list = append(list, partition{role: "data", kind: linuxKind, start: start, size: end - start})
	} else {
		list = append(list, partition{role: "root", kind: rootKind, start: start, size: end - start})
	}
	if last := list[len(list)-1]; last.size < minSystem {
		return nil, fmt.Errorf("it is too small: its %s leave %s for the partition %s, which needs %s", sizeText(size), sizeText(max(0, last.size)), last.role, sizeText(minSystem))
	}
	return list, nil
}
