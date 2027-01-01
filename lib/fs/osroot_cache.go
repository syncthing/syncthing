// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package fs

import (
	"os"
	"sync"
	"testing"
	"time"
)

const rootCloseDelay = 15 * time.Second

var globalOSRootCache = &osRootCache{
	entries: make(map[string]*osRootCacheEntry),
}

type osRootCache struct {
	mut     sync.Mutex
	entries map[string]*osRootCacheEntry
}

type osRootCacheEntry struct {
	mut        sync.Mutex
	root       *os.Root
	closeTimer *time.Timer
	usage      int
}

// take returns an os.Root for the given path, and a close function that
// must be called exactly once when the root is no longer needed.
func (c *osRootCache) take(path string) (*os.Root, func(), error) {
	c.mut.Lock()
	// we avoid holding c.mut while operating on the entry root, so that an
	// I/O stall for one folder would not block others
	entry := c.entries[path]
	if entry == nil {
		entry = &osRootCacheEntry{}
		c.entries[path] = entry
	}
	c.mut.Unlock()

	entry.mut.Lock()
	defer entry.mut.Unlock()

	if entry.root == nil {
		// assign a new root
		root, err := os.OpenRoot(path)
		if err != nil {
			return nil, nil, err
		}
		entry.root = root
	} else if entry.closeTimer != nil {
		// cancel a pending close
		entry.closeTimer.Stop()
		entry.closeTimer = nil
	}

	// mark it as in use
	entry.usage++

	return entry.root, entry.close, nil
}

func (e *osRootCacheEntry) close() {
	e.mut.Lock()
	defer e.mut.Unlock()

	e.usage--
	if e.usage > 0 {
		return
	}

	delay := rootCloseDelay
	if testing.Testing() {
		delay = testingRootCloseDelay
	}

	if delay == 0 {
		e.root.Close()
		e.root = nil
		e.closeTimer = nil
		return
	}

	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		if e.closeTimer != timer {
			// handle re-use while we slept
			return
		}
		e.root.Close()
		e.root = nil
		e.closeTimer = nil
	})

	e.closeTimer = timer
}
