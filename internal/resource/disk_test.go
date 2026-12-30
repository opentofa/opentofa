// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"strings"
	"testing"
)

func TestDiskArguments(t *testing.T) {
	arguments := Disk{}.Arguments()
	tests := []struct{ argument, value, want string }{
		{"device", "/dev/disk/by-id/nvme-Samsung_1", ""},
		{"device", "/dev/disk/by-path/pci-0000:00:04.0", ""},
		{"device", "/dev/sda", "another disk after a restart"},
		{"device", "/dev/disk/by-label/data", "another disk after a restart"},
		{"device", "/dev/disk/by-id/../../sda", "another disk after a restart"},
		{"device", "/dev/disk/by-path/pci-1-part/by-partuuid", "another disk after a restart"},
		{"device", "/dev/disk/by-id/", "another disk after a restart"},
		{"device", "/dev/disk/by-id/nvme-Samsung_1-part2", "a partition"},
		{"erase", "0123456789abcdef0123456789abcdef", ""},
		{"erase", "true", "fingerprint"},
		{"erase", "", "fingerprint"},
		{"erase", "0123456789abcdef", "fingerprint"},
		{"erase", "0123456789abcdef0123456789abcdef\n", "fingerprint"},
		{"esp_size", "1G", ""},
		{"esp_size", "100M", "at least 260M"},
		{"root_size", "40G", ""},
		{"root_size", "1T", ""},
		{"root_size", "100%", "whole number"},
		{"root_size", "1.5G", "whole number"},
		{"root_size", "512M", "at least 1G"},
	}
	for _, tt := range tests {
		if got := arguments[tt.argument].Check(tt.value); (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s = %q: got %q, want %q", tt.argument, tt.value, got, tt.want)
		}
	}
}

func TestDiskIsNeverRemoved(t *testing.T) {
	if (Disk{}).Removable(false) || (Disk{}).Removable(true) || (Disk{}).Delete("/", "/dev/disk/by-id/a") == nil {
		t.Error("a disk can be removed")
	}
	if Restorable("disk") {
		t.Error("a disk can be put back")
	}
}

func TestDiskLayout(t *testing.T) {
	const size = 10*gibibyte + 512
	list, err := layout(size, map[string]string{"esp_size": "512M"})
	if err != nil {
		t.Fatal(err)
	}
	want := []partition{
		{"bios", biosBootKind, mebibyte, mebibyte},
		{"esp", espKind, 2 * mebibyte, 512 * mebibyte},
		{"root", rootKind, 514 * mebibyte, 10*gibibyte - 515*mebibyte},
	}
	for i := range want {
		if len(list) != len(want) || list[i] != want[i] {
			t.Fatalf("got %+v, want %+v", list, want)
		}
	}
	list, err = layout(size, map[string]string{"esp_size": "512M", "root_size": "4G"})
	if err != nil || len(list) != 4 || list[2].size != 4*gibibyte || list[3].role != "data" || list[3].start+list[3].size != 10*gibibyte-mebibyte {
		t.Errorf("got %+v (%v), want the rest of the disk in the last partition", list, err)
	}
	for _, options := range []map[string]string{{"esp_size": "10G"}, {"esp_size": "512M", "root_size": "9G"}, {"esp_size": "512M", "root_size": "1T"}, {}} {
		if list, err := layout(size, options); err == nil {
			t.Errorf("%v: got %+v, want an error", options, list)
		}
	}
}
