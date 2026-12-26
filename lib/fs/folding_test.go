// Copyright (C) 2017 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package fs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/text/unicode/norm"
)

var caseCases = [][2]string{
	{"", ""},
	{"hej", "hej"},
	{"HeJ!@#", "hej!@#"},
	// Western Europe diacritical stuff is trivial.
	{"ÜBERRÄKSMÖRGÅS", "u\u0308berra\u0308ksmo\u0308rga\u030as"},
	// As are ligatures.
	{"Æglefinus", "æglefinus"},
	{"Ĳssel", "ĳssel"},
	// Cyrillic seems regular as well.
	{"Привет", "привет"},
	// Greek has multiple lower case characters for things depending on
	// context; we should always choose the same one.
	{"Ὀδυσσεύς", "ο\u0313δυσσευ\u0301σ"},
	{"ὈΔΥΣΣΕΎΣ", "ο\u0313δυσσευ\u0301σ"},
	// Arabic doesn't do case folding.
	{"العَرَبِيَّة", "العَرَبِيَّة"},
	// Neither does Hebrew.
	{"עברית", "עברית"},
	// Nor Chinese, in any variant.
	{"汉语-漢語 or 中文", "汉语-漢語 or 中文"},
	// Nor katakana, as far as I can tell.
	{"チャーハン", "チャーハン"},
	// Some special Unicode characters, however, are folded by OSes.
	{"\u212A", "k"},
	// Composed and decomposed spellings fold to the same NFD key.
	{"Ä", "a\u0308"},
	{"A\u0308", "a\u0308"},
	{"a\u0308", "a\u0308"},
	{"ſ\u0301", "s\u0301"},
	{"ś", "s\u0301"},
	// Full case folding keeps the dot in both spellings of İ (#11001).
	{"İ", "i\u0307"},
	{"İI", "i\u0307i"},
	{"I\u0307I", "i\u0307i"},
	{"I\u0307kinci", "i\u0307kinci"},
	{"TEST-İ.txt", "test-i\u0307.txt"},
	{"test-i\u0307.txt", "test-i\u0307.txt"},
	{"ı", "ı"},
	// Full Unicode case folding can expand one character into several.
	{"Reichwaldstraße", "reichwaldstrasse"},
	{"Reichwaldstrasse", "reichwaldstrasse"},
	{"Straße", "strasse"},
	{"ẞ", "ss"},
	{"ﬁ", "fi"},
	{"ﬃ", "ffi"},
	{"ſ", "s"},
	{"ς", "σ"},
	// U+0345 sorts after the circumflex before it folds to iota (D145).
	{"\u1fb3\u0302", "α\u0302ι"},
	{"α\u0345\u0302", "α\u0302ι"},
	{"α\u0302\u0345", "α\u0302ι"},
	{"a\ufff9b", "a\ufff9b"}, // Interlinear annotation anchors remain.
	// tests from https://github.com/golang/text/blob/346443b1/cases/fold_test.go#L13
	{"aﬃﬄaﬆ", "affifflast"},
	{"Iİiı\u0345", "ii\u0307iıι"},
	{"µµΜΜςσΣΣ", "μμμμσσσσ"},
}

var benchmarkCases = [][2]string{
	{"img_202401241010.jpg", "ASCII lowercase"},
	{"IMG_202401241010.jpg", "ASCII mixedcase start"},
	{"img_202401241010.JPG", "ASCII mixedcase end"},
	{"wir_kinder_aus_bullerbü.epub", "Latin1 lowercase"},
	{"Wir_Kinder_aus_Bullerbü.epub", "Latin1 mixedcase start"},
	{"wir_kinder_aus_bullerbü.EPUB", "Latin1 mixedcase end"},
	{"translated_ウェブの国際化.html", "Unicode lowercase"},
	{"Translated_ウェブの国際化.html", "Unicode mixedcase start"},
	{"translated_ウェブの国際化.HTML", "Unicode mixedcase end"},
}

func TestUnicodeLowercaseNormalized(t *testing.T) {
	for _, tc := range caseCases {
		res := UnicodeLowercaseNormalized(tc[0])
		if res != tc[1] {
			t.Errorf("\ninput: %q\t(%+q)\ngot:   %q\t(%+q)\nwant:  %q\t(%+q)",
				tc[0], tc[0], res, res, tc[1], tc[1])
		}
	}
}

func BenchmarkUnicodeLowercase(b *testing.B) {
	for _, c := range benchmarkCases {
		b.Run(c[1], func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				UnicodeLowercaseNormalized(c[0])
			}
		})
	}
}

// Use the spelling returned by the directory. Some filesystems normalize
// the name on creation, so this may differ from the name we wrote.
func createCasefoldFile(t *testing.T, dir, name string) (*caseFilesystem, string) {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// On macOS, exFAT can list a decomposed name that unlink rejects.
	// Remove the file by its original spelling before directory cleanup.
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Error(err)
		}
	})

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one directory entry, got %d", len(entries))
	}
	return newCaseFilesystem(NewFilesystem(FilesystemTypeBasic, dir)), entries[0].Name()
}

// Keep mounts outside t.TempDir. If unmounting fails, cleanup must
// leave the mounted filesystem alone.
func casefoldMountPoint(t *testing.T) string {
	t.Helper()
	mount, err := os.MkdirTemp("", "syncthing-fold-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(mount); err != nil && !os.IsNotExist(err) {
			t.Error(err)
		}
	})
	return mount
}

// List the filesystem to test in short mode first.
func testCasefoldImages(t *testing.T, formats []string, test func(*testing.T, string)) {
	t.Helper()
	if os.Getenv("STFSTESTIMAGES") != "1" {
		t.Skip("Set STFSTESTIMAGES=1 to test case folding on temporary disk images")
	}

	if testing.Short() {
		formats = formats[:1]
	} else {
		t.Run("native", func(t *testing.T) {
			testCasefold(t, t.TempDir(), false)
		})
	}

	for _, format := range formats {
		t.Run(format, func(t *testing.T) {
			test(t, format)
		})
	}
}

// We use the filesystem's lookup result to decide what Lstat should
// return. On casefolded ext4 and f2fs we also check the lookup result
// against wantLinux.
func testCasefold(t *testing.T, root string, linuxCasefold bool) {
	check := func(name, lookup string, wantLinux, wantCache bool) {
		t.Run(name+"="+lookup, func(t *testing.T) {
			native, cached := testCasefoldLookup(t, root, name, lookup)
			if linuxCasefold && native != wantLinux {
				t.Errorf("filesystem match %v, want %v", native, wantLinux)
			}
			if cached != wantCache {
				t.Errorf("cache match %v, want %v", cached, wantCache)
			}
		})
	}

	// Use the expected spelling so a bug in our folding doesn't change
	// the name we ask the filesystem to open.
	for _, tc := range caseCases {
		name, folded := tc[0], tc[1]
		if name == "" {
			continue
		}
		if name == "\u1fb3\u0302" || name == "α\u0345\u0302" {
			// Linux folds U+0345 to iota before reordering the marks.
			// D145 reorders them first, leaving the circumflex on alpha.
			check(name, folded, false, true)
			check(name, "αι\u0302", true, false)
			continue
		}
		check(name, folded, true, true)
		if composed := norm.NFC.String(folded); composed != folded {
			check(name, composed, true, true)
		}
	}

	// Other spellings of the same name, including those from #11001.
	check("Reichwaldstraße", "reichwaldstraße", true, true)
	check("İ", "I\u0307", true, true)
	check("I\u0307", "İ", true, true)
	check("ß", "ss", true, true)
	check("ss", "ß", true, true)
	check("ẞ", "ß", true, true)
	check("é", "e\u0301", true, true)

	// Folding must keep the dot on İ and leave dotless ı alone.
	check("TEST-İ.txt", "test-i.txt", false, false)
	check("İI", "ii", false, false)
	check("I\u0307I", "ii", false, false)
	check("I\u0307kinci", "ikinci", false, false)
	check("İ", "i", false, false)
	check("ı", "i", false, false)
	check("ı", "I", false, false)

	// Linux ignores some characters and folds Cherokee differently.
	check("a\u00adb", "ab", true, false)
	check("a\ufe0fb", "ab", true, false)
	check("a\u034fb", "ab", true, false)
	check("βß\u13f8", "βssᏰ", true, false)
	check("ab\u13fc\uab7aꭰ", "abᏴᎪᎠ", true, false)
}

func testCasefoldLookup(t *testing.T, root, name, lookup string) (native, cached bool) {
	t.Helper()

	// Use a separate directory for each pair as several names fold alike.
	dir, err := os.MkdirTemp(root, "fold-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	fsys, stored := createCasefoldFile(t, dir, name)

	// Ask the OS and the cache independently. The cache should return
	// the spelling we got back from the directory.
	_, osErr := os.ReadFile(filepath.Join(dir, lookup))
	real, cacheErr := fsys.realCase(lookup)
	if osErr != nil && !IsNotExist(osErr) {
		t.Fatal(osErr)
	}
	if cacheErr != nil && !IsNotExist(cacheErr) {
		t.Fatal(cacheErr)
	}
	native, cached = osErr == nil, cacheErr == nil
	if cached && real != stored {
		t.Errorf("realCase(%+q) = %+q, want %+q", lookup, real, stored)
	}
	if native != cached {
		t.Logf("%+q as %+q: filesystem match %v, cache match %v", stored, lookup, native, cached)
	}

	// Lstat first asks the OS, then uses the cache to check the spelling.
	// A miss in either looks like a missing file to the caller. In #11001
	// the OS found the file but we couldn't find it in the cache.
	_, err = fsys.Lstat(lookup)
	switch {
	case !native || !cached:
		if !IsNotExist(err) {
			t.Errorf("Lstat(%+q) = %v, want file not found", lookup, err)
		}
	case norm.NFC.String(stored) == norm.NFC.String(lookup):
		// A difference in normalization alone isn't a case conflict.
		if err != nil {
			t.Errorf("Lstat(%+q): %v", lookup, err)
		}
	default:
		var conflict *CaseConflictError
		if !errors.As(err, &conflict) || conflict.Given != lookup || conflict.Real != stored {
			t.Errorf("Lstat(%+q) = %v, want case conflict with %+q", lookup, err, stored)
		}
	}
	return native, cached
}
