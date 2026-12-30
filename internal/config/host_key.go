// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/transport"
)

// hostKeyName is the argument of a host with the fingerprints of the keys that its
// machine may have: one, or a list of them.
const hostKeyName = "host_key"

// listed returns a text as the list that only has it, and another value as it is.
func listed(value cty.Value) cty.Value {
	switch {
	case value.Type() != cty.String:
		return value
	case value.IsNull():
		return cty.NullVal(cty.List(cty.String))
	}
	return cty.ListVal([]cty.Value{value})
}

// checkHostKey returns what is wrong with a known list of fingerprints, some of which
// may not be known.
func checkHostKey(list cty.Value) string {
	if list.IsNull() {
		return ""
	}
	if list.LengthInt() == 0 {
		return "A host_key has at least one fingerprint. Without this argument, the configuration of SSH tells which keys are known."
	}
	for _, one := range list.AsValueSlice() {
		if one.IsKnown() && (one.IsNull() || !transport.IsFingerprint(one.AsString())) {
			return "A host_key is the SHA256 fingerprint of a key of the machine, as ssh-keygen -l shows it: SHA256: and 43 characters."
		}
	}
	return ""
}
