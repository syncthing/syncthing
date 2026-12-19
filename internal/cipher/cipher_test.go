// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package cipher

import (
	"bytes"
	"testing"
)

func TestSealOpen(t *testing.T) {
	for _, tc := range []struct {
		name          string
		newSealer     func(*[32]byte) (Sealer, error)
		deterministic bool
	}{
		{"Miscreant", NewMiscreantSealer, true},
		{"Chacha", NewChachaSealer, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newSealer := func(key [32]byte) Sealer {
				t.Helper()
				s, err := tc.newSealer(&key)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			sender := newSealer([32]byte{1})
			receiver := newSealer([32]byte{1})
			other := newSealer([32]byte{2})

			for _, plaintext := range [][]byte{nil, []byte("hello"), bytes.Repeat([]byte{0, 0xff}, 128)} {
				sealed := sender.Seal(plaintext)
				if bytes.Equal(sealed, sender.Seal(plaintext)) != tc.deterministic {
					t.Errorf("Seal(%d bytes): expected deterministic = %v", len(plaintext), tc.deterministic)
				}
				got, err := receiver.Open(sealed)
				if err != nil || !bytes.Equal(got, plaintext) {
					t.Fatalf("Open(Seal(%d bytes)) returned %x, %v", len(plaintext), got, err)
				}
				if _, err := other.Open(sealed); err == nil {
					t.Error("Open accepted the wrong key")
				}
				if _, err := receiver.Open(sealed[:len(sealed)-1]); err == nil {
					t.Error("Open accepted truncated ciphertext")
				}
				sealed[0] ^= 1
				if _, err := receiver.Open(sealed); err == nil {
					t.Error("Open accepted modified ciphertext")
				}
			}
			if _, err := receiver.Open(nil); err == nil {
				t.Error("Open accepted empty ciphertext")
			}
		})
	}
}
