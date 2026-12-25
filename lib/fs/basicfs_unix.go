// Copyright (C) 2016 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

//go:build !windows

package fs

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const optNoFollow = syscall.O_NOFOLLOW

func (f *BasicFilesystem) getRoot() (*os.Root, error) {
	return f.getOSRoot()
}

func openFile(root *os.Root, name string, flags int, mode os.FileMode) (*os.File, error) {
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

func (f *BasicFilesystem) CreateSymlink(target, name string) error {
	root, err := f.getRoot()
	if err != nil {
		return err
	}
	return root.Symlink(target, name)
}

func (f *BasicFilesystem) ReadSymlink(name string) (string, error) {
	root, err := f.getRoot()
	if err != nil {
		return "", err
	}
	return root.Readlink(name)
}

// Unhide is a noop on unix, as unhiding files requires renaming them.
// We still check that the relative path does not try to escape the root
func (f *BasicFilesystem) Unhide(name string) error {
	root, err := f.getRoot()
	if err != nil {
		return err
	}
	_, err = root.Lstat(name)
	return err
}

// Hide is a noop on unix, as hiding files requires renaming them.
// We still check that the relative path does not try to escape the root
func (f *BasicFilesystem) Hide(name string) error {
	root, err := f.getRoot()
	if err != nil {
		return err
	}
	_, err = root.Lstat(name)
	return err
}

func (*BasicFilesystem) Roots() ([]string, error) {
	return []string{"/"}, nil
}

func (f *BasicFilesystem) Lchown(name, uid, gid string) error {
	nuid, err := strconv.Atoi(uid)
	if err != nil {
		return err
	}
	ngid, err := strconv.Atoi(gid)
	if err != nil {
		return err
	}
	root, err := f.getRoot()
	if err != nil {
		return err
	}
	return root.Lchown(name, nuid, ngid)
}

func (f *BasicFilesystem) Remove(name string) error {
	root, err := f.getRoot()
	if err != nil {
		return err
	}
	return root.Remove(name)
}

// unrootedChecked returns the path relative to the folder root (same as
// unrooted) or an error if the given path is not a subpath and handles the
// special case when the given path is the folder root without a trailing
// pathseparator.
func (f *BasicFilesystem) unrootedChecked(absPath string, roots []string) (string, *WatchEventOutsideRootError) {
	for _, root := range roots {
		// Make sure the root ends with precisely one path separator, to
		// ease prefix comparisons.
		root := strings.TrimRight(root, string(PathSeparator)) + string(PathSeparator)

		if absPath+string(PathSeparator) == root {
			return ".", nil
		}
		if rel, err := filepath.Rel(root, absPath); err == nil && filepath.IsLocal(rel) {
			return rel, nil
		}
	}
	return "", f.newErrWatchEventOutsideRoot(absPath, roots)
}

var evalSymlinks = filepath.EvalSymlinks

// watchPaths adjust the folder root for use with the notify backend and the
// corresponding absolute path to be passed to notify to watch name.
func (f *BasicFilesystem) watchPaths(name string) (string, []string, error) {
	root, err := evalSymlinks(f.rootPath)
	if err != nil {
		return "", nil, err
	}

	absName, err := rooted(name, root)
	if err != nil {
		return "", nil, err
	}

	return filepath.Join(absName, "..."), []string{root}, nil
}
