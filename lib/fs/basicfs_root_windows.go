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

// filesystemRoot is the subset of os.Root used on Windows.
type filesystemRoot interface {
	Chmod(string, os.FileMode) error
	Chtimes(string, time.Time, time.Time) error
	Lstat(string) (os.FileInfo, error)
	Mkdir(string, os.FileMode) error
	MkdirAll(string, os.FileMode) error
	OpenFile(string, int, os.FileMode) (*os.File, error)
	Remove(string) error
	RemoveAll(string) error
	Rename(string, string) error
}

func (f *BasicFilesystem) getRoot() (filesystemRoot, error) {
	if f.junctionsAsDirs {
		return junctionRoot{f}, nil
	}
	return f.getOSRoot()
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
