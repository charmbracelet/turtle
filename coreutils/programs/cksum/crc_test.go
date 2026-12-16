package cksum

import (
	"math/rand/v2"
	"testing"

	"charm.land/turtle/coreutils/internal/testutil"
)

// refCRC is the bitwise checksum of the specification, with no tables.
func refCRC(data []byte) uint32 {
	var v uint32
	step := func(b byte) {
		v ^= uint32(b) << 24
		for range 8 {
			if v&0x80000000 != 0 {
				v = v<<1 ^ 0x04c11db7
			} else {
				v <<= 1
			}
		}
	}
	for _, b := range data {
		step(b)
	}
	for n := len(data); n > 0; n >>= 8 {
		step(byte(n))
	}
	return ^v
}

func TestCrcMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	lengths := []int{0, 1, 7, 8, 9, 15, 16, 17, 32*1024 - 1, 32 * 1024, 32*1024 + 9, 100_003}
	for range 300 {
		lengths = append(lengths, rng.IntN(10001))
	}

	for _, n := range lengths {
		data := make([]byte, n)
		for i := range data {
			data[i] = byte(rng.Uint32())
		}
		want := refCRC(data)

		var c crc
		rest := data
		for len(rest) > 0 {
			k := min(len(rest), 1+rng.IntN(64))
			c.write(rest[:k])
			rest = rest[k:]
		}
		c.writeSize(int64(n))
		if got := ^c.value; got != want {
			t.Fatalf("chunked checksum of %d bytes = %d, want %d", n, got, want)
		}

		got, size, err := crcSum(t.Context(), &testutil.ShortReader{Data: data, Rand: rng})
		if err != nil {
			t.Fatal(err)
		}
		if got != want || size != uint64(n) {
			t.Fatalf("crcSum of %d bytes = %d %d, want %d %d", n, got, size, want, n)
		}
	}
}
