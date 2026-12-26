// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package fs

import (
	"os"
	"time"
)

// filesystemRoot is the subset of os.Root used by BasicFilesystem.
type filesystemRoot interface {
	Chmod(string, os.FileMode) error
	Chtimes(string, time.Time, time.Time) error
	Lchown(string, int, int) error
	Lstat(string) (os.FileInfo, error)
	Mkdir(string, os.FileMode) error
	MkdirAll(string, os.FileMode) error
	OpenFile(string, int, os.FileMode) (*os.File, error)
	Readlink(string) (string, error)
	Remove(string) error
	RemoveAll(string) error
	Rename(string, string) error
	Symlink(string, string) error
}

func (f *BasicFilesystem) withOSRoot(fn func(filesystemRoot) error) error {
	root, err := f.takeOSRoot()
	if err != nil {
		return err
	}
	defer f.returnOSRoot()
	return fn(root)
}

func (f *BasicFilesystem) takeOSRoot() (filesystemRoot, error) {
	f.rootMut.Lock()
	defer f.rootMut.Unlock()

	if f.rootCloseTimer != nil {
		// Cancel any pending close timer now that we're live again.
		f.rootCloseTimer.Stop()
		f.rootCloseTimer = nil
	}

	if f.root != nil {
		// Use the existing root.
		f.rootUsage++
		return f.root, nil
	}

	// Create a new root. The usage count is one.

	root, err := os.OpenRoot(f.rootPath)
	if err != nil {
		return nil, err
	}
	f.root = root
	f.rootUsage = 1

	return root, nil
}

func (f *BasicFilesystem) returnOSRoot() {
	f.rootMut.Lock()
	defer f.rootMut.Unlock()

	f.rootUsage--
	if f.rootUsage > 0 {
		// Use remains; no closing.
		return
	}

	if f.rootCloseDelay == 0 {
		// We should close immediately; no timer juggling.
		f.root.Close()
		f.root = nil
		return
	}

	// Schedule closing the root in the future.

	var timer *time.Timer
	timer = time.AfterFunc(f.rootCloseDelay, func() {
		f.rootMut.Lock()
		defer f.rootMut.Unlock()
		if f.rootCloseTimer != timer {
			return
		}
		f.root.Close()
		f.root = nil
		f.rootCloseTimer = nil
	})
	f.rootCloseTimer = timer
}
