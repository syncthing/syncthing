// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

//go:build linux

package fs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMountCasefold(t *testing.T) {
	formats := []string{"ext4", "f2fs", "lowntfs-3g", "ntfs3", "ntfs-3g", "tmpfs", "vfat"}
	testCasefoldImages(t, formats, testLinuxCasefold)
}

func testLinuxCasefold(t *testing.T, fsType string) {
	if os.Geteuid() != 0 {
		t.Skip("Mounting a filesystem requires root")
	}
	if fsType == "f2fs" {
		if _, err := exec.LookPath("mkfs.f2fs"); err != nil {
			t.Skip(err)
		}
		supported, err := os.ReadFile("/proc/filesystems")
		if err != nil || !strings.Contains(string(supported), "\tf2fs\n") {
			t.Skip("f2fs not loaded")
		}
	}

	// Check for umount before we mount anything.
	for _, tool := range []string{"mount", "umount"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatal(err)
		}
	}

	run := func(name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", cmd, err, out)
		}
	}

	mount := casefoldMountPoint(t)
	var image string
	if fsType != "tmpfs" {
		image = filepath.Join(t.TempDir(), "fs.img")
		// mkfs.ext4 can create the image itself.
		if fsType != "ext4" {
			run("truncate", "-s", "128M", image)
		}
	}

	switch fsType {
	case "ext4":
		run("mkfs.ext4", "-F", "-O", "casefold", image, "128M")
		run("mount", "-t", fsType, "-o", "loop", image, mount)
	case "f2fs":
		run("mkfs.f2fs", "-C", "utf8", "-O", "casefold", image)
		run("mount", "-t", fsType, "-o", "loop", image, mount)
	case "lowntfs-3g", "ntfs3", "ntfs-3g":
		run("mkfs.ntfs", "-F", "-Q", image)
		switch fsType {
		case "lowntfs-3g":
			run(fsType, "-o", "ignore_case", image, mount)
		case "ntfs3":
			run("mount", "-t", fsType, "-o", "loop,nocase", image, mount)
		case "ntfs-3g":
			run(fsType, image, mount)
		}
	case "tmpfs":
		run("mount", "-t", "tmpfs", "-o", "casefold", "tmpfs", mount)
	case "vfat":
		run("mkfs.vfat", "-F", "32", image)
		run("mount", "-t", fsType, "-o", "loop,utf8,check=n,shortname=mixed", image, mount)
	default:
		t.Fatalf("Unknown filesystem %q", fsType)
	}
	t.Cleanup(func() { run("umount", mount) })

	dir := filepath.Join(mount, "tmp")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	// On these filesystems case folding is enabled per directory.
	switch fsType {
	case "ext4", "f2fs", "tmpfs":
		run("chattr", "+F", dir)
	}

	testCasefold(t, dir, fsType == "ext4" || fsType == "f2fs")
}
