// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/provider/registry/registrytest"
)

func TestCheckSignature(t *testing.T) {
	const day = 24 * time.Hour
	file := []byte("sums")
	good := registrytest.NewKey(t, day, 0)
	other := registrytest.NewKey(t, day, 0)
	expired := registrytest.NewKey(t, 10*day, 5*day)
	revoked := func(reason packet.ReasonForRevocation) *registrytest.Key {
		key := registrytest.NewKey(t, day, 0)
		if err := key.Entity.RevokeKey(reason, "", nil); err != nil {
			t.Fatal(err)
		}
		return key
	}
	replaced, stolen := revoked(packet.KeySuperseded), revoked(packet.KeyCompromised)
	altered := good.Sign(file, time.Hour)
	altered[len(altered)-1] ^= 1
	tests := []struct {
		name      string
		keys      []string
		signature []byte
		signer    registry.Signer
		err       string
	}{
		{"good", []string{good.Text()}, good.Sign(file, time.Hour), registry.Signer{Fingerprint: good.Fingerprint()}, ""},
		{"one of the keys", []string{"unreadable", other.Text(), good.Text()}, good.Sign(file, time.Hour), registry.Signer{Fingerprint: good.Fingerprint()}, ""},
		{"another key", []string{other.Text()}, good.Sign(file, time.Hour), registry.Signer{}, "no key that the registry gives"},
		{"another file", []string{good.Text()}, good.Sign([]byte("other"), time.Hour), registry.Signer{}, "the signature is wrong"},
		{"altered", []string{good.Text()}, altered, registry.Signer{}, "the signature is wrong"},
		{"empty", []string{good.Text()}, nil, registry.Signer{}, "no key that the registry gives"},
		{"not a signature", []string{good.Text()}, []byte("<html>"), registry.Signer{}, "the signature is wrong"},
		{"no key", nil, good.Sign(file, time.Hour), registry.Signer{}, "no key that the registry gives"},
		{"before the key expired", []string{expired.Text()}, expired.Sign(file, day), registry.Signer{Fingerprint: expired.Fingerprint(), Expired: true}, ""},
		{"after the key expired", []string{expired.Text()}, expired.Sign(file, 6*day), registry.Signer{}, "had expired"},
		{"replaced key", []string{replaced.Text()}, replaced.Sign(file, time.Hour), registry.Signer{}, "is revoked"},
		{"stolen key", []string{stolen.Text()}, stolen.Sign(file, time.Hour), registry.Signer{}, "is revoked"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signer, err := registry.CheckSignature(tt.keys, file, tt.signature)
			if signer != tt.signer {
				t.Errorf("got %+v, want %+v", signer, tt.signer)
			}
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Errorf("got the error %v, want %q", err, tt.err)
			}
		})
	}
}
