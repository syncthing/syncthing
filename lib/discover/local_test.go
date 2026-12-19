// Copyright (C) 2016 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package discover

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"testing"

	"github.com/syncthing/syncthing/internal/gen/discoproto"
	"github.com/syncthing/syncthing/lib/events"
	"github.com/syncthing/syncthing/lib/protocol"
)

func TestLocalInstanceID(t *testing.T) {
	c, err := NewLocal(protocol.LocalDeviceID, ":0", &fakeAddressLister{}, events.NoopLogger, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go c.Serve(ctx)
	defer cancel()

	lc := c.(*localClient)

	p0, ok := lc.announcementPkt(1, nil)
	if !ok {
		t.Fatal("unexpectedly not ok")
	}
	p1, ok := lc.announcementPkt(2, nil)
	if !ok {
		t.Fatal("unexpectedly not ok")
	}
	if bytes.Equal(p0, p1) {
		t.Error("each generated packet should have a new instance id")
	}
}

func TestLocalInstanceIDShouldTriggerNew(t *testing.T) {
	c, err := NewLocal(protocol.LocalDeviceID, ":0", &fakeAddressLister{}, events.NoopLogger, nil)
	if err != nil {
		t.Fatal(err)
	}

	lc := c.(*localClient)
	src := &net.UDPAddr{IP: []byte{10, 20, 30, 40}, Port: 50}

	new := lc.registerDevice(src, &discoproto.Announce{
		Id:         padDeviceID(10),
		Addresses:  []string{"tcp://0.0.0.0:22000"},
		InstanceId: 1234567890,
	})

	if !new {
		t.Fatal("first register should be new")
	}

	new = lc.registerDevice(src, &discoproto.Announce{
		Id:         padDeviceID(10),
		Addresses:  []string{"tcp://0.0.0.0:22000"},
		InstanceId: 1234567890,
	})

	if new {
		t.Fatal("second register should not be new")
	}

	new = lc.registerDevice(src, &discoproto.Announce{
		Id:         padDeviceID(42),
		Addresses:  []string{"tcp://0.0.0.0:22000"},
		InstanceId: 1234567890,
	})

	if !new {
		t.Fatal("new device ID should be new")
	}

	new = lc.registerDevice(src, &discoproto.Announce{
		Id:         padDeviceID(10),
		Addresses:  []string{"tcp://0.0.0.0:22000"},
		InstanceId: 91234567890,
	})

	if !new {
		t.Fatal("new instance ID should be new")
	}
}

func padDeviceID(bs ...byte) []byte {
	var padded [32]byte
	copy(padded[:], bs)
	return padded[:]
}

func TestFilterUndialable(t *testing.T) {
	addrs := []string{
		"quic://[2001:db8::1]:22000",             // OK
		"tcp://192.0.2.42:22000",                 // OK
		"quic://[2001:db8::1]:0",                 // remove, port zero
		"tcp://192.0.2.42:0",                     // remove, port zero
		"quic://[::]:22000",                      // OK
		"tcp://0.0.0.0:22000",                    // OK
		"tcp://[2001:db8::1]",                    // remove, no port
		"tcp://192.0.2.42",                       // remove, no port
		"tcp://foo:bar",                          // remove, host/port does not resolve
		"tcp://127.0.0.1:22000",                  // remove, not usable from outside
		"tcp://[::1]:22000",                      // remove, not usable from outside
		"tcp://224.1.2.3:22000",                  // remove, not usable from outside (multicast)
		"tcp://[fe80::9ef:dff1:b332:5e56]:55681", // OK
		"pure garbage",                           // remove, garbage
		"",                                       // remove, garbage
	}
	exp := []string{
		"quic://[2001:db8::1]:22000",
		"tcp://192.0.2.42:22000",
		"quic://[::]:22000",
		"tcp://0.0.0.0:22000",
		"tcp://[fe80::9ef:dff1:b332:5e56]:55681",
	}
	res := filterUndialableLocal(addrs)
	if fmt.Sprint(res) != fmt.Sprint(exp) {
		t.Log(res)
		t.Error("filterUndialableLocal returned invalid addresses")
	}
}

func TestLocalEncryption(t *testing.T) {
	client := func(key *[32]byte) *localClient {
		t.Helper()
		c, err := NewLocal(protocol.LocalDeviceID, ":0", &fakeAddressLister{}, events.NoopLogger, key)
		if err != nil {
			t.Fatal(err)
		}
		return c.(*localClient)
	}
	key := &[32]byte{1, 2, 3}
	sender, receiver := client(key), client(key)
	plain := client(nil)
	cleartext, _ := plain.announcementPkt(42, nil)
	packet, _ := sender.announcementPkt(42, nil)
	again, _ := sender.announcementPkt(42, nil)
	if bytes.Equal(packet, again) || bytes.Contains(packet, protocol.LocalDeviceID[:]) {
		t.Fatal("expected randomized encryption of the device ID")
	}
	decode := func(c *localClient, packet []byte) ([]byte, bool) {
		return c.announcementPayload(binary.BigEndian.Uint32(packet), packet[4:])
	}
	if payload, ok := decode(receiver, packet); !ok || !bytes.Equal(payload, cleartext[4:]) {
		t.Fatal("encrypted announcement did not round trip")
	}
	if _, ok := decode(plain, cleartext); !ok {
		t.Fatal("plaintext announcement rejected")
	}
	if _, ok := decode(plain, packet); ok {
		t.Fatal("unkeyed client accepted encrypted announcement")
	}
	if _, ok := decode(receiver, cleartext); ok {
		t.Fatal("keyed client accepted plaintext")
	}
	if _, ok := decode(client(&[32]byte{42}), packet); ok {
		t.Fatal("accepted wrong key")
	}
	for i := 4; i < len(packet); i++ {
		if _, ok := decode(receiver, packet[:i]); ok {
			t.Fatalf("accepted truncated packet of length %d", i)
		}
	}
	packet[len(packet)-1] ^= 1
	if _, ok := decode(receiver, packet); ok {
		t.Fatal("accepted tampered packet")
	}
}
