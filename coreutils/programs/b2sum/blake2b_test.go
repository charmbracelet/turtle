package b2sum

import (
	"bytes"
	"encoding/hex"
	"hash"
	"testing"
)

// The BLAKE2b digests of inputs used by the tests. The full-size digest of
// "abc" is the known answer of the RFC 7693 example trace in Appendix A; the
// others are the answers of the test module in Appendix E, which this package
// also runs as a whole.
const (
	abc512 = "ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d1" +
		"7d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923"
	abc256 = "bddd813c634239723171ef3fee98579b94964e3bb1cb3e427262c8c068d52319"
	abc384 = "6f56a82c8e7ef526dfe182eb5212f7db9df1317e57815dbda46083fc30f54ee6" +
		"c66ba83be64b302d7cba6ce15bb556f4"
	empty512 = "786a02f742015903c6c6fd852552d272912f4740e15847618a86e217f71f5419" +
		"d25e1031afee585313896444934eb04b903a685b1448b755d56f701afe9be2ce"
)

// byteSeq returns a sequence longer than one block, as the self-test module of
// the RFC grows it from a Fibonacci generator.
func byteSeq(n int) []byte {
	b := make([]byte, n)
	selftestFill(b, uint32(n))
	return b
}

// selftestFill writes the deterministic byte sequence of the RFC 7693 test
// module into b, seeded with seed.
func selftestFill(b []byte, seed uint32) {
	a, c := uint32(0xDEAD4BAD)*seed, uint32(1)
	for i := range b {
		t := a + c
		a, c = c, t
		b[i] = byte(t >> 24)
	}
}

func TestBlake2b(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		size  int
		want  string
	}{
		{name: "empty input", input: nil, size: 64, want: empty512},
		{name: "the abc vector of the RFC", input: []byte("abc"), size: 64, want: abc512},
		{name: "abc truncated to 256 bits", input: []byte("abc"), size: 32, want: abc256},
		{name: "abc truncated to 384 bits", input: []byte("abc"), size: 48, want: abc384},
		{
			name: "a whole block", input: bytes.Repeat([]byte("x"), blake2bBlockSize), size: 32,
			want: "164ffb7089bae6f5a62fb0795e751dc9e88eac92e1a5b2fafe93a25abf2d9c3b",
		},
		{
			name: "one byte over a block", input: bytes.Repeat([]byte("x"), blake2bBlockSize+1), size: 32,
			want: "03b0758fa71d249c846c2304a2b9996e6ae66ffa7e5528f9e612e089a360fc8d",
		},
		{
			name: "a long input", input: byteSeq(1024), size: 64,
			want: "3b824548e1ba9c9e8510079458158a03a2150bda57cf363b907025cae965a96a" +
				"e1f1c2ec41a60b7ebe1e2ac2eff4c9b5ade91954015966c5f01618b7c3b77a3e",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h, err := NewHash(test.size)
			if err != nil {
				t.Fatalf("NewHash(%d) error = %v", test.size, err)
			}
			if n, err := h.Write(test.input); err != nil || n != len(test.input) {
				t.Fatalf("Write() = %d, %v, want %d, nil", n, err, len(test.input))
			}
			if got := hex.EncodeToString(h.Sum(nil)); got != test.want {
				t.Errorf("Sum() = %s, want %s", got, test.want)
			}
		})
	}
}

// TestBlake2bKeyed pins the keyed mode, kept in the package for the self-test
// of the RFC, against answers produced by the reference C program of RFC 7693
// Appendix C compiled verbatim from the RFC text.
func TestBlake2bKeyed(t *testing.T) {
	tests := []struct {
		name   string
		keyHex string
		input  []byte
		size   int
		want   string
	}{
		{
			name:   "the key abc over a short input",
			keyHex: "616263",
			input:  []byte("hello\n"),
			size:   64,
			want: "fc5194c55a2113bd0c9228b259c7d087944589e98ae31cbf79e920de935f72dd" +
				"17d5fc3b7fc2841ea8c8a41e10a5ed35d520f58f0b42f8c22b874428e012465e",
		},
		{
			name:   "the key abc truncated to 256 bits",
			keyHex: "616263",
			input:  []byte("hello\n"),
			size:   32,
			want:   "bd07706e605ead1adef793eab6fea75c40069d21b373a5d6d659e8e80e6f7a68",
		},
		{
			name:   "a two byte key",
			keyHex: "6162",
			input:  []byte("hello\n"),
			size:   64,
			want: "c63a9f5d0135dcfcd2b14f62a74c2b70a5b2987efd62fd4e3c1c9412a7e8a0b2" +
				"134829a5275ba6b370025fd69f022ea206a91542dd4a4c618548f47975298c0f",
		},
		{
			name:   "a four byte key over a short input",
			keyHex: "abcd",
			input:  []byte("hello\n"),
			size:   64,
			want: "6b753b5c65a267ef3bf06fc3944f59563ab8d00a8f7d1ada25eb3960be8fd5fe" +
				"f912b99e9854123c004ecb5d9269ae757fe3a457a672a13848175ac13b1943d5",
		},
		{
			name: "the largest key over the empty input",
			keyHex: "0000000000000000000000000000000000000000000000000000000000000000" +
				"0000000000000000000000000000000000000000000000000000000000000000",
			input: nil,
			size:  64,
			want: "4ca23316a1e03ef625d6e775a450c3b54fe6ac037c0d14b70845d6cf36b4951e" +
				"8945e5286ef6b99379a134aa416a89ef7c730661aaa9b7f35dd58e1b65f91ad6",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			key, err := hex.DecodeString(test.keyHex)
			if err != nil {
				t.Fatalf("hex.DecodeString(%s) error = %v", test.keyHex, err)
			}
			h, err := newBlake2b(test.size, key)
			if err != nil {
				t.Fatalf("newBlake2b(%d, key) error = %v", test.size, err)
			}
			h.Write(test.input)
			if got := hex.EncodeToString(h.Sum(nil)); got != test.want {
				t.Errorf("Sum() = %s, want %s", got, test.want)
			}
		})
	}
}

// TestBlake2bSelfTest runs the validation of the test module in Appendix E of
// RFC 7693: the unkeyed and keyed digests of several lengths over a series of
// deterministic inputs are hashed together, and the grand hash must come out
// as the RFC states.
func TestBlake2bSelfTest(t *testing.T) {
	const want = "c23a7800d98123bd10f506c61e29da5603d763b8bbad2e737f5e765a7bccd475"

	grand, err := NewHash(32)
	if err != nil {
		t.Fatalf("NewHash(32) error = %v", err)
	}
	for _, outlen := range []int{20, 32, 48, 64} {
		for _, inlen := range []int{0, 3, 128, 129, 255, 1024} {
			in := make([]byte, inlen)
			selftestFill(in, uint32(inlen))
			key := make([]byte, outlen)
			selftestFill(key, uint32(outlen))

			h, err := newBlake2b(outlen, nil)
			if err != nil {
				t.Fatalf("newBlake2b(%d, nil) error = %v", outlen, err)
			}
			h.Write(in)
			grand.Write(h.Sum(nil))

			kh, err := newBlake2b(outlen, key)
			if err != nil {
				t.Fatalf("newBlake2b(%d, key) error = %v", outlen, err)
			}
			kh.Write(in)
			grand.Write(kh.Sum(nil))
		}
	}

	if got := hex.EncodeToString(grand.Sum(nil)); got != want {
		t.Errorf("grand hash = %s, want %s", got, want)
	}
}

func TestBlake2bInterface(t *testing.T) {
	var _ hash.Hash = (*blake2b)(nil)

	t.Run("invalid sizes are refused", func(t *testing.T) {
		for _, size := range []int{0, -1, blake2bMaxSize + 1} {
			if _, err := NewHash(size); err == nil {
				t.Errorf("NewHash(%d) error = nil, want an error", size)
			}
		}
		if _, err := newBlake2b(32, bytes.Repeat([]byte("k"), blake2bMaxSize+1)); err == nil {
			t.Error("newBlake2b() with a long key error = nil, want an error")
		}
	})

	t.Run("Size and BlockSize", func(t *testing.T) {
		h, err := NewHash(48)
		if err != nil {
			t.Fatalf("NewHash(48) error = %v", err)
		}
		if got := h.Size(); got != 48 {
			t.Errorf("Size() = %d, want 48", got)
		}
		if got := h.BlockSize(); got != blake2bBlockSize {
			t.Errorf("BlockSize() = %d, want %d", got, blake2bBlockSize)
		}
	})

	t.Run("Sum leaves the hash untouched", func(t *testing.T) {
		h, err := NewHash(64)
		if err != nil {
			t.Fatalf("NewHash(64) error = %v", err)
		}
		h.Write([]byte("hello\n"))
		first := hex.EncodeToString(h.Sum(nil))
		second := hex.EncodeToString(h.Sum(nil))
		if first != second {
			t.Errorf("Sum() = %s, want the unchanged %s", second, first)
		}
		h.Write([]byte("hello\n"))
		if got := hex.EncodeToString(h.Sum(nil)); got == first {
			t.Error("Sum() after more writes didn't change")
		}
	})

	t.Run("appending to the given buffer", func(t *testing.T) {
		h, err := NewHash(32)
		if err != nil {
			t.Fatalf("NewHash(32) error = %v", err)
		}
		h.Write([]byte("abc"))
		raw, _ := hex.DecodeString(abc256)
		want := append([]byte("x="), raw...)
		if got := h.Sum([]byte("x=")); !bytes.Equal(got, want) {
			t.Errorf("Sum(in) = %x, want %x", got, want)
		}
	})

	t.Run("Reset starts a new message", func(t *testing.T) {
		h, err := NewHash(64)
		if err != nil {
			t.Fatalf("NewHash(64) error = %v", err)
		}
		h.Write(byteSeq(300))
		h.Reset()
		h.Write([]byte("abc"))
		if got, want := hex.EncodeToString(h.Sum(nil)), abc512; got != want {
			t.Errorf("Sum() after Reset = %s, want %s", got, want)
		}
	})

	t.Run("writes in chunks match a single write", func(t *testing.T) {
		input := byteSeq(1000)
		single, err := NewHash(64)
		if err != nil {
			t.Fatalf("NewHash(64) error = %v", err)
		}
		single.Write(input)

		chunked, err := NewHash(64)
		if err != nil {
			t.Fatalf("NewHash(64) error = %v", err)
		}
		for i := 0; i < len(input); i += 97 {
			chunked.Write(input[i:min(i+97, len(input))])
		}

		if !bytes.Equal(single.Sum(nil), chunked.Sum(nil)) {
			t.Error("Sum() of chunked writes differs from a single write")
		}
	})
}
