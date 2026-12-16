package b2sum

import (
	"encoding/binary"
	"fmt"
	"hash"
	"math/bits"
)

const (
	blake2bBlockSize = 128
	blake2bMaxSize   = 64
	blake2bMaxKey    = 64
)

// The BLAKE2b constants of RFC 7693. The IV is the one shared with SHA-512,
// and the two last SIGMA rows repeat the first two, as rounds 10 and 11
// reuse SIGMA[0] and SIGMA[1].
var blake2bIV = [8]uint64{
	0x6a09e667f3bcc908, 0xbb67ae8584caa73b,
	0x3c6ef372fe94f82b, 0xa54ff53a5f1d36f1,
	0x510e527fade682d1, 0x9b05688c2b3e6c1f,
	0x1f83d9abfb41bd6b, 0x5be0cd19137e2179,
}

var blake2bSigma = [12][16]byte{
	{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	{14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
	{11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4},
	{7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8},
	{9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13},
	{2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9},
	{12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11},
	{13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10},
	{6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5},
	{10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0},
	{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	{14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
}

// blake2b is the BLAKE2b hash of RFC 7693, writing digests of size bytes. A
// non-empty key is hashed as the first block, as the keyed mode asks.
type blake2b struct {
	h      [8]uint64
	buf    [blake2bBlockSize]byte
	key    []byte
	offset int
	t0, t1 uint64
	size   int
}

// NewHash returns a keyless BLAKE2b hash writing digests of size bytes.
func NewHash(size int) (hash.Hash, error) {
	return newBlake2b(size, nil)
}

func newBlake2b(size int, key []byte) (*blake2b, error) {
	if size < 1 || size > blake2bMaxSize {
		return nil, fmt.Errorf("blake2b: digest size %d out of range", size)
	}
	if len(key) > blake2bMaxKey {
		return nil, fmt.Errorf("blake2b: key size %d out of range", len(key))
	}
	b := &blake2b{size: size, key: key}
	b.Reset()
	return b, nil
}

func (b *blake2b) Size() int { return b.size }

func (b *blake2b) BlockSize() int { return blake2bBlockSize }

func (b *blake2b) Reset() {
	b.h = blake2bIV
	b.h[0] ^= 0x01010000 ^ uint64(len(b.key))<<8 ^ uint64(b.size)
	b.offset, b.t0, b.t1 = 0, 0, 0
	b.buf = [blake2bBlockSize]byte{}
	if len(b.key) > 0 {
		copy(b.buf[:], b.key)
		b.offset = blake2bBlockSize
	}
}

// Write holds the last block back until it is known not to be the final one,
// since the last block is compressed with the final flag and the exact byte
// count.
func (b *blake2b) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if b.offset == blake2bBlockSize {
			b.add(blake2bBlockSize)
			b.compress(false)
			b.offset = 0
		}
		c := copy(b.buf[b.offset:], p)
		b.offset += c
		p = p[c:]
	}
	return n, nil
}

// Sum finishes the message over a copy of the state, so the hash can keep
// being written to.
func (b *blake2b) Sum(in []byte) []byte {
	c := *b
	c.add(c.offset)
	clear(c.buf[c.offset:])
	c.compress(true)

	var words [blake2bMaxSize]byte
	for i, h := range c.h {
		binary.LittleEndian.PutUint64(words[i*8:], h)
	}
	return append(in, words[:c.size]...)
}

func (b *blake2b) add(n int) {
	t, carry := bits.Add64(b.t0, uint64(n), 0)
	b.t0, b.t1 = t, b.t1+carry
}

// compress keeps the working vector in locals, which the compiler holds in
// registers, rather than in an array indexed by each G call.
func (b *blake2b) compress(last bool) {
	h := &b.h
	v0, v1, v2, v3, v4, v5, v6, v7 := h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7]
	v8, v9, v10, v11 := blake2bIV[0], blake2bIV[1], blake2bIV[2], blake2bIV[3]
	v12 := blake2bIV[4] ^ b.t0
	v13 := blake2bIV[5] ^ b.t1
	v14, v15 := blake2bIV[6], blake2bIV[7]
	if last {
		v14 = ^v14
	}

	var m [16]uint64
	for i := range m {
		m[i] = binary.LittleEndian.Uint64(b.buf[i*8:])
	}
	for i := range blake2bSigma {
		s := &blake2bSigma[i]
		v0, v4, v8, v12 = g(v0, v4, v8, v12, m[s[0]], m[s[1]])
		v1, v5, v9, v13 = g(v1, v5, v9, v13, m[s[2]], m[s[3]])
		v2, v6, v10, v14 = g(v2, v6, v10, v14, m[s[4]], m[s[5]])
		v3, v7, v11, v15 = g(v3, v7, v11, v15, m[s[6]], m[s[7]])
		v0, v5, v10, v15 = g(v0, v5, v10, v15, m[s[8]], m[s[9]])
		v1, v6, v11, v12 = g(v1, v6, v11, v12, m[s[10]], m[s[11]])
		v2, v7, v8, v13 = g(v2, v7, v8, v13, m[s[12]], m[s[13]])
		v3, v4, v9, v14 = g(v3, v4, v9, v14, m[s[14]], m[s[15]])
	}
	h[0] ^= v0 ^ v8
	h[1] ^= v1 ^ v9
	h[2] ^= v2 ^ v10
	h[3] ^= v3 ^ v11
	h[4] ^= v4 ^ v12
	h[5] ^= v5 ^ v13
	h[6] ^= v6 ^ v14
	h[7] ^= v7 ^ v15
}

func g(a, b, c, d, x, y uint64) (uint64, uint64, uint64, uint64) {
	a += b + x
	d = bits.RotateLeft64(d^a, -32)
	c += d
	b = bits.RotateLeft64(b^c, -24)
	a += b + y
	d = bits.RotateLeft64(d^a, -16)
	c += d
	b = bits.RotateLeft64(b^c, -63)
	return a, b, c, d
}
