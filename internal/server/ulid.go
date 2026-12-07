package server

import (
	"crypto/rand"
	"strings"
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// newULID returns a 26-character ULID: 48 bits of millisecond timestamp followed by
// 80 random bits, in Crockford base32, so ids sort by creation time and cannot be guessed.
func newULID(ms int64) string {
	var b [16]byte
	for i := 5; i >= 0; i-- {
		b[i] = byte(ms)
		ms >>= 8
	}
	rand.Read(b[6:])
	// 128 bits into 26 base32 digits: the first digit carries only the top 3 bits.
	var out [26]byte
	out[0] = crockford[b[0]>>5]
	out[1] = crockford[b[0]&0x1f]
	acc, bits, n := uint(0), 0, 2
	for _, c := range b[1:] {
		acc = acc<<8 | uint(c)
		bits += 8
		for bits >= 5 {
			bits -= 5
			out[n] = crockford[acc>>bits&0x1f]
			n++
		}
	}
	return string(out[:])
}

// validULID reports whether s has the shape of a ULID (after upper-casing).
func validULID(s string) bool {
	if len(s) != 26 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune(crockford, c) {
			return false
		}
	}
	return true
}
