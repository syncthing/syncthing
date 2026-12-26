// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

//go:build !windows

package fs

import (
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

const optNoFollow = syscall.O_NOFOLLOW

func openFile(root filesystemRoot, name string, flags int, mode os.FileMode) (*os.File, error) {
	if flags&OptFollow != 0 {
		return root.OpenFile(name, flags&^OptFollow, mode)
	}
	const exclusiveCreate = os.O_CREATE | os.O_EXCL
	if flags&(os.O_CREATE|os.O_TRUNC) == 0 || flags&exclusiveCreate == exclusiveCreate {
		return root.OpenFile(name, flags|optNoFollow, mode)
	}

	// Root.OpenFile may follow the final symlink even with O_NOFOLLOW.
	// Resolve the parent inside the root and let openat enforce O_NOFOLLOW
	// before creating or truncating anything.
	dir, base := filepath.Split(name)
	if base == "" || base == "." || base == ".." || mode != mode.Perm() {
		return nil, &os.PathError{Op: "openat", Path: name, Err: os.ErrInvalid}
	}
	if dir == "" {
		dir = "."
	}
	parent, err := root.OpenFile(dir, unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	defer parent.Close()

	fd, err := unix.Openat(int(parent.Fd()), base, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(mode))
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	return os.NewFile(uintptr(fd), name), nil
}

func (f *BasicFilesystem) withRoot(fn func(filesystemRoot) error) error {
	return f.withOSRoot(fn)
}
