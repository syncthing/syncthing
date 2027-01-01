// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package cipher

import (
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"sync"

	"github.com/miscreant/miscreant.go"
	"golang.org/x/crypto/chacha20poly1305"
)

type Sealer interface {
	Seal([]byte) []byte
	Open([]byte) ([]byte, error)
}

type miscreantSealer struct {
	mut    sync.Mutex
	cipher *miscreant.Cipher
}

func NewMiscreantSealer(key *[32]byte) (Sealer, error) {
	misc, err := miscreant.NewAESCMACSIV(key[:])
	if err != nil {
		return nil, err
	}
	return &miscreantSealer{cipher: misc}, nil
}

func (m *miscreantSealer) Seal(data []byte) []byte {
	m.mut.Lock()
	defer m.mut.Unlock()
	bs, err := m.cipher.Seal(nil, data)
	if err != nil {
		panic("can't happen: " + err.Error())
	}
	return bs
}

func (m *miscreantSealer) Open(data []byte) ([]byte, error) {
	m.mut.Lock()
	defer m.mut.Unlock()
	return m.cipher.Open(nil, data)
}

type chachaSealer struct {
	mut    sync.Mutex
	cipher cipher.AEAD
}

func (m *chachaSealer) Seal(data []byte) []byte {
	m.mut.Lock()
	defer m.mut.Unlock()
	var nonce [chacha20poly1305.NonceSizeX]byte
	rand.Read(nonce[:])
	return m.cipher.Seal(nonce[:], nonce[:], data, nil)
}

func (m *chachaSealer) Open(data []byte) ([]byte, error) {
	if len(data) < chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
		return nil, errors.New("short ciphertext")
	}
	m.mut.Lock()
	defer m.mut.Unlock()
	return m.cipher.Open(nil, data[:chacha20poly1305.NonceSizeX], data[chacha20poly1305.NonceSizeX:], nil)
}

func NewChachaSealer(key *[32]byte) (Sealer, error) {
	aead, err := chacha20poly1305.NewX(key[:])
	if err != nil {
		return nil, err
	}
	return &chachaSealer{cipher: aead}, nil
}
