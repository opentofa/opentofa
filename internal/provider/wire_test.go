// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/opentofa/opentofa/internal/provider/tfplugin5"
	"github.com/opentofa/opentofa/internal/provider/tfplugin6"
)

// TestSameFormInBothVersions checks that the messages of the version 5 that tofa
// uses are read the same way by a provider of the version 6.
func TestSameFormInBothVersions(t *testing.T) {
	calls := map[protoreflect.Name]protoreflect.Name{
		"PrepareProviderConfig": "ValidateProviderConfig", "Configure": "ConfigureProvider", "ValidateResourceTypeConfig": "ValidateResourceConfig",
		"UpgradeResourceState": "UpgradeResourceState", "ReadResource": "ReadResource", "PlanResourceChange": "PlanResourceChange",
		"ApplyResourceChange": "ApplyResourceChange", "ValidateDataSourceConfig": "ValidateDataResourceConfig", "ReadDataSource": "ReadDataSource",
		"ImportResourceState": "ImportResourceState",
	}
	old := tfplugin5.File_tfplugin5_tfplugin5_proto.Services().ByName("Provider").Methods()
	recent := tfplugin6.File_tfplugin6_tfplugin6_proto.Services().ByName("Provider").Methods()
	for from, to := range calls {
		before, after := old.ByName(from), recent.ByName(to)
		if before == nil || after == nil {
			t.Fatalf("%s or %s is missing", from, to)
		}
		sameForm(t, before.Input(), after.Input(), map[protoreflect.FullName]bool{})
		sameForm(t, before.Output(), after.Output(), map[protoreflect.FullName]bool{})
	}
}

func sameForm(t *testing.T, before, after protoreflect.MessageDescriptor, seen map[protoreflect.FullName]bool) {
	t.Helper()
	if seen[before.FullName()] {
		return
	}
	seen[before.FullName()] = true
	for i := range before.Fields().Len() {
		field := before.Fields().Get(i)
		if field.Name() == "prepared_config" {
			// The version 6 no longer has it, and tofa does not read it.
			continue
		}
		other := after.Fields().ByNumber(field.Number())
		if other == nil || other.Name() != field.Name() || other.Kind() != field.Kind() || other.Cardinality() != field.Cardinality() {
			t.Errorf("%s has another form in the version 6: %v", field.FullName(), other)
			continue
		}
		if field.Message() != nil {
			sameForm(t, field.Message(), other.Message(), seen)
		}
		if values := field.Enum(); values != nil {
			for j := range values.Values().Len() {
				if value := values.Values().Get(j); other.Enum().Values().ByNumber(value.Number()) == nil {
					t.Errorf("%s is not in the version 6", value.FullName())
				}
			}
		}
	}
}
