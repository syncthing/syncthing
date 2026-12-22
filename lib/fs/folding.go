// Copyright (C) 2017 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package fs

import (
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// UnicodeLowercaseNormalized returns the key for Unicode canonical caseless
// matching (Unicode Standard, section 3.13, D145).
func UnicodeLowercaseNormalized(s string) string {
	if isASCII, isLower := isASCII(s); isASCII {
		if isLower {
			return s
		}
		return toLowerASCII(s)
	}

	// Decompose first so combining marks are in canonical order when we
	// fold. Case folding itself needn't preserve normalization.
	return norm.NFD.String(cases.Fold().String(norm.NFD.String(s)))
}

func isASCII(s string) (bool, bool) {
	isLower := true
	for _, b := range []byte(s) {
		if b > unicode.MaxASCII {
			return false, isLower
		}
		if 'A' <= b && b <= 'Z' {
			isLower = false
		}
	}
	return true, isLower
}

func toLowerASCII(s string) string {
	var (
		b   strings.Builder
		pos int
	)
	b.Grow(len(s))
	for i, c := range []byte(s) {
		if c < 'A' || 'Z' < c {
			continue
		}
		if pos < i {
			b.WriteString(s[pos:i])
		}
		pos = i + 1
		b.WriteByte(c + 'a' - 'A')
	}
	if pos != len(s) {
		b.WriteString(s[pos:])
	}
	return b.String()
}
