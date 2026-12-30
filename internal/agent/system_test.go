// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/resource"
)

func TestSystemIsOnlyInstalledFromTheLiveSystem(t *testing.T) {
	client := connect(t, &Server{Root: t.TempDir()})
	object := &resource.Object{Attributes: map[string]string{"distribution": "debian", "disk": "/dev/disk/by-id/none"}, Options: map[string]string{"hostname": "web"}}
	known := map[string]string{"disk.table_uuid": "a", "system_id": "b"}
	for _, request := range []Request{
		{Operation: Read, Type: "system", Key: "debian", Object: object, Known: known},
		{Operation: Write, Type: "system", Object: object, Known: known},
	} {
		if got, err := client.Do(request); err == nil || !strings.Contains(err.Error(), "live system") {
			t.Errorf("%s: got %v (%v), want an error", request.Operation, got, err)
		}
	}
	if _, err := client.Do(Request{Operation: Delete, Type: "system", Key: "debian"}); err == nil || !strings.Contains(err.Error(), "not deleted") {
		t.Errorf("got %v, want an error", err)
	}
}
