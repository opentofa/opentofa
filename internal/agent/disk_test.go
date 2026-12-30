// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/resource"
)

func TestDiskIsOnlyManagedOnARunningSystem(t *testing.T) {
	client := connect(t, &Server{Root: t.TempDir()})
	object := &resource.Object{Attributes: map[string]string{"device": "/dev/disk/by-id/none"}, Options: map[string]string{"esp_size": "512M"}}
	for _, request := range []Request{
		{Operation: Read, Type: "disk", Key: "/dev/disk/by-id/none", Object: object, Known: map[string]string{"table_uuid": "a"}},
		{Operation: Write, Type: "disk", Object: object},
	} {
		if got, err := client.Do(request); err == nil || !strings.Contains(err.Error(), "only managed on") {
			t.Errorf("%s: got %v (%v), want an error", request.Operation, got, err)
		}
	}
	if _, err := client.Do(Request{Operation: Delete, Type: "disk", Key: "/dev/disk/by-id/none"}); err == nil || !strings.Contains(err.Error(), "never erased") {
		t.Errorf("got %v, want an error", err)
	}
}
