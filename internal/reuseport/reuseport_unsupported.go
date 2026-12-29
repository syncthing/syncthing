// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

//go:build illumos

package reuseport

import "net"

func ListenPacket(network, address string) (net.PacketConn, error) {
	return net.ListenPacket(network, address)
}
