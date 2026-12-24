// Copyright (C) 2015 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

//go:build !linux && !android && !windows

package fs

import "os"

func (f *BasicFilesystem) underlyingLstat(name string) (os.FileInfo, error) {
	// Stat/Lstat are fast system calls, and we need to keep them that way,
	// because we do it thousands and millions of times while scanning.
	// (*os.Root).Stat/Lstat is orders of magnitude slower than standard
	// OS package, because it traverses the whole directory chain using
	// openAt. We can't afford that, so for these calls specifically we do
	// the quicker lexicographic-only patch check and then use the standard
	// OS call.
	name, err := f.rooted(name)
	if err != nil {
		return nil, err
	}
	return os.Lstat(name)
}
