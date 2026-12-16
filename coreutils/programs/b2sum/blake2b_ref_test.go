package b2sum

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"math/rand/v2"
	"testing"
)

// refBlake2b hashes data in one go with a plain array-indexed compression,
// as RFC 7693 writes it.
func refBlake2b(size int, key, data []byte) []byte {
	h := blake2bIV
	h[0] ^= 0x01010000 ^ uint64(len(key))<<8 ^ uint64(size)
	var msg []byte
	if len(key) > 0 {
		var k [blake2bBlockSize]byte
		copy(k[:], key)
		msg = append(k[:], data...)
	} else {
		msg = data
	}
	var t uint64
	for {
		var blk [blake2bBlockSize]byte
		n := copy(blk[:], msg)
		msg = msg[n:]
		t += uint64(n)
		last := len(msg) == 0
		refCompress(&h, &blk, t, last)
		if last {
			break
		}
	}
	out := make([]byte, blake2bMaxSize)
	for i, w := range h {
		binary.LittleEndian.PutUint64(out[i*8:], w)
	}
	return out[:size]
}

func refCompress(h *[8]uint64, blk *[blake2bBlockSize]byte, t uint64, last bool) {
	var v, m [16]uint64
	copy(v[:8], h[:])
	copy(v[8:], blake2bIV[:])
	v[12] ^= t
	if last {
		v[14] = ^v[14]
	}
	for i := range m {
		m[i] = binary.LittleEndian.Uint64(blk[i*8:])
	}
	g := func(a, b, c, d int, x, y uint64) {
		v[a] += v[b] + x
		v[d] = bits.RotateLeft64(v[d]^v[a], -32)
		v[c] += v[d]
		v[b] = bits.RotateLeft64(v[b]^v[c], -24)
		v[a] += v[b] + y
		v[d] = bits.RotateLeft64(v[d]^v[a], -16)
		v[c] += v[d]
		v[b] = bits.RotateLeft64(v[b]^v[c], -63)
	}
	for _, s := range blake2bSigma {
		g(0, 4, 8, 12, m[s[0]], m[s[1]])
		g(1, 5, 9, 13, m[s[2]], m[s[3]])
		g(2, 6, 10, 14, m[s[4]], m[s[5]])
		g(3, 7, 11, 15, m[s[6]], m[s[7]])
		g(0, 5, 10, 15, m[s[8]], m[s[9]])
		g(1, 6, 11, 12, m[s[10]], m[s[11]])
		g(2, 7, 8, 13, m[s[12]], m[s[13]])
		g(3, 4, 9, 14, m[s[14]], m[s[15]])
	}
	for i := range h {
		h[i] ^= v[i] ^ v[i+8]
	}
}

func TestBlake2bMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	tests := []struct {
		name string
		key  bool
	}{
		{name: "keyless"},
		{name: "keyed", key: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lengths := []int{0, 1, 127, 128, 129, 255, 256, 257}
			for range 200 {
				lengths = append(lengths, rng.IntN(10001))
			}
			for _, n := range lengths {
				size := 1 + rng.IntN(blake2bMaxSize)
				var key []byte
				if test.key {
					key = make([]byte, 1+rng.IntN(blake2bMaxKey))
					for i := range key {
						key[i] = byte(rng.Uint32())
					}
				}
				data := make([]byte, n)
				for i := range data {
					data[i] = byte(rng.Uint32())
				}

				h, err := newBlake2b(size, key)
				if err != nil {
					t.Fatal(err)
				}
				rest := data
				for len(rest) > 0 {
					k := min(len(rest), 1+rng.IntN(300))
					h.Write(rest[:k])
					rest = rest[k:]
				}
				if got, want := h.Sum(nil), refBlake2b(size, key, data); !bytes.Equal(got, want) {
					t.Fatalf("size %d, key %d, %d bytes: got %x, want %x", size, len(key), n, got, want)
				}
			}
		})
	}
}
