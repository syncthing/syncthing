// Copyright (C) 2016 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

//go:build !windows

package fs

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var testingRootCloseDelay = 1 * time.Second

func (f *BasicFilesystem) CreateSymlink(target, name string) error {
	return f.withRoot(func(root filesystemRoot) error {
		return root.Symlink(target, name)
	})
}

func (f *BasicFilesystem) ReadSymlink(name string) (string, error) {
	var target string
	err := f.withRoot(func(root filesystemRoot) error {
		var err error
		target, err = root.Readlink(name)
		return err
	})
	return target, err
}

// Unhide is a noop on unix, as unhiding files requires renaming them.
// We still check that the relative path does not try to escape the root
func (f *BasicFilesystem) Unhide(name string) error {
	return f.withRoot(func(root filesystemRoot) error {
		_, err := root.Lstat(name)
		return err
	})
}

// Hide is a noop on unix, as hiding files requires renaming them.
// We still check that the relative path does not try to escape the root
func (f *BasicFilesystem) Hide(name string) error {
	return f.withRoot(func(root filesystemRoot) error {
		_, err := root.Lstat(name)
		return err
	})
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
	return f.withRoot(func(root filesystemRoot) error {
		return root.Lchown(name, nuid, ngid)
	})
}

func (f *BasicFilesystem) Remove(name string) error {
	return f.withRoot(func(root filesystemRoot) error {
		return root.Remove(name)
	})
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
