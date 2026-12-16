package digest

import (
	"math/rand/v2"
	"testing"

	"charm.land/turtle/coreutils/internal/testutil"
)

func refBSD(data []byte) uint32 {
	var s uint32
	for _, x := range data {
		s = (s>>1 | (s&1)<<15) + uint32(x)
		s &= 0xffff
	}
	return s
}

func refSysV(data []byte) uint32 {
	var s uint32
	for _, x := range data {
		s += uint32(x)
	}
	s = (s & 0xffff) + (s >> 16)
	return (s & 0xffff) + (s >> 16)
}

func TestLegacyMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	lengths := []int{0, 1, 2, chunkSize - 1, chunkSize, chunkSize + 1, 3*chunkSize + 5}
	for range 300 {
		lengths = append(lengths, rng.IntN(10001))
	}
	tests := []struct {
		name   string
		legacy Legacy
		ref    func([]byte) uint32
	}{
		{name: "bsd", legacy: BSD, ref: refBSD},
		{name: "sysv", legacy: SysV, ref: refSysV},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, n := range lengths {
				data := make([]byte, n)
				for i := range data {
					data[i] = byte(rng.Uint32())
				}
				got, size, err := test.legacy.Sum(t.Context(), &testutil.ShortReader{Data: data, Rand: rng})
				if err != nil {
					t.Fatal(err)
				}
				if want := test.ref(data); got != want || size != int64(n) {
					t.Fatalf("sum of %d bytes = %d %d, want %d %d", n, got, size, want, n)
				}
			}
		})
	}

	// The System V sum wraps at 32 bits before folding, which only shows past
	// 16 MiB of 0xff bytes.
	t.Run("sysv wraps", func(t *testing.T) {
		data := make([]byte, 1<<24+12345)
		for i := range data {
			data[i] = 0xff
		}
		got, _, err := SysV.Sum(t.Context(), &testutil.ShortReader{Data: data, Rand: rng})
		if err != nil {
			t.Fatal(err)
		}
		if want := refSysV(data); got != want {
			t.Fatalf("sum = %d, want %d", got, want)
		}
	})
}
