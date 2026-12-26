// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

//go:build windows

package fs

import (
	"os"
	"time"
)

const optNoFollow = 0 // not defined for Windows

func openFile(root filesystemRoot, name string, flags int, mode os.FileMode) (*os.File, error) {
	return root.OpenFile(name, flags&^OptFollow, mode)
}

func (f *BasicFilesystem) withRoot(fn func(filesystemRoot) error) error {
	if f.junctionsAsDirs {
		return fn(junctionRoot{f})
	}
	return f.withOSRoot(fn)
}

// os.Root rejects absolute junction targets even when they point inside the
// root. In junction mode we only check paths lexically and let Windows
// resolve reparse points, including those pointing outside the root.
type junctionRoot struct {
	fs *BasicFilesystem
}

func (r junctionRoot) Chmod(name string, mode os.FileMode) error {
	path, err := r.fs.rooted(name)
	if err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func (r junctionRoot) Chtimes(name string, atime, mtime time.Time) error {
	path, err := r.fs.rooted(name)
	if err != nil {
		return err
	}
	return os.Chtimes(path, atime, mtime)
}

func (r junctionRoot) Lchown(name string, uid, gid int) error {
	path, err := r.fs.rooted(name)
	if err != nil {
		return err
	}
	return os.Lchown(path, uid, gid)
}

func (r junctionRoot) Lstat(name string) (os.FileInfo, error) {
	path, err := r.fs.rooted(name)
	if err != nil {
		return nil, err
	}
	return os.Lstat(path)
}

func (r junctionRoot) Mkdir(name string, perm os.FileMode) error {
	path, err := r.fs.rooted(name)
	if err != nil {
		return err
	}
	return os.Mkdir(path, perm)
}

func (r junctionRoot) MkdirAll(name string, perm os.FileMode) error {
	path, err := r.fs.rooted(name)
	if err != nil {
		return err
	}
	return os.MkdirAll(path, perm)
}

func (r junctionRoot) OpenFile(name string, flags int, mode os.FileMode) (*os.File, error) {
	path, err := r.fs.rooted(name)
	if err != nil {
		return nil, err
	}
	return os.OpenFile(path, flags, mode)
}

func (r junctionRoot) Readlink(name string) (string, error) {
	return "", errNotSupported
}

func (r junctionRoot) Remove(name string) error {
	path, err := r.fs.rooted(name)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

func (r junctionRoot) RemoveAll(name string) error {
	path, err := r.fs.rooted(name)
	if err != nil {
		return err
	}
	return os.RemoveAll(path)
}

func (r junctionRoot) Rename(oldName, newName string) error {
	oldPath, err := r.fs.rooted(oldName)
	if err != nil {
		return err
	}
	newPath, err := r.fs.rooted(newName)
	if err != nil {
		return err
	}
	return os.Rename(oldPath, newPath)
}

func (r junctionRoot) Symlink(target, name string) error {
	return errNotSupported
}
