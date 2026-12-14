package digest

import (
	"crypto/sha512"
	"fmt"
	"hash"
	"strconv"
	"strings"
	"testing"

	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/internal/testutil"
)

// testVarSize is a size-parameterized algorithm, as b2sum is: it hashes like
// SHA-512 and writes only the first bytes of the digest.
var testVarSize = Algorithm{
	Name: "vsum",
	Tag:  "VAR",
	Usage: `Usage: vsum [OPTION]... [FILE]...
Print or check variable-size checksums.

With no FILE, or when FILE is -, read standard input.

  -c, --check
         read checksums from the FILES and check them
  -l, --length=BITS
         digest length in bits
` + stdopts.Tail,
	MaxSize:     64,
	NewSize:     newVarSize,
	SizeOptions: []SizeOption{{Long: "length", Short: 'l', Valued: true, Set: setVarBits}},
}

// newVarSize returns a SHA-512 hash writing the first size bytes of its digest.
func newVarSize(size int) (hash.Hash, error) {
	if size < 1 || size > 64 {
		return nil, fmt.Errorf("var: digest size %d out of range", size)
	}
	return truncHash{sha512.New(), size}, nil
}

// truncHash keeps a hash which writes only the first bytes of its digest.
type truncHash struct {
	hash.Hash
	size int
}

func (h truncHash) Size() int { return h.size }

func (h truncHash) Sum(in []byte) []byte {
	return append(in, h.Hash.Sum(nil)[:h.size]...)
}

// setVarBits takes the --length of the run in bits, as b2sum does, with zero
// restoring the default.
func setVarBits(size *int, value string) error {
	bits, err := strconv.Atoi(value)
	if err != nil || bits < 0 || bits > 512 || bits%8 != 0 {
		return fmt.Errorf("invalid number of bits: '%s'", value)
	}
	if bits == 0 {
		bits = 512
	}
	*size = bits / 8
	return nil
}

func TestVariableSizeDigests(t *testing.T) {
	full := helloSHA512
	part := helloSHA512[:32]

	tests := []testutil.Case{
		{
			Name: "the default length is the maximum",
			FS:   testFS(),
			Args: []string{"hello.txt"},
			Want: full + "  hello.txt\n",
		},
		{
			Name: "the explicit maximum length",
			FS:   testFS(),
			Args: []string{"--length=512", "hello.txt"},
			Want: full + "  hello.txt\n",
		},
		{
			Name: "a truncated length",
			FS:   testFS(),
			Args: []string{"-l", "128", "hello.txt"},
			Want: part + "  hello.txt\n",
		},
		{
			Name: "zero asks for the default",
			FS:   testFS(),
			Args: []string{"--length=0", "hello.txt"},
			Want: full + "  hello.txt\n",
		},
		{
			Name: "zero restores the default after another length",
			FS:   testFS(),
			Args: []string{"-l", "128", "-l", "0", "hello.txt"},
			Want: full + "  hello.txt\n",
		},
		{
			Name: "the tag of the maximum has no suffix",
			FS:   testFS(),
			Args: []string{"--tag", "hello.txt"},
			Want: "VAR (hello.txt) = " + full + "\n",
		},
		{
			Name: "the tag of a shorter length tells it",
			FS:   testFS(),
			Args: []string{"--tag", "-l", "128", "hello.txt"},
			Want: "VAR-128 (hello.txt) = " + part + "\n",
		},
		{
			Name:     "a length above the maximum is refused",
			FS:       testFS(),
			Args:     []string{"-l", "513", "hello.txt"},
			WantErr:  "vsum: invalid number of bits: '513'\nTry 'vsum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a length which isn't a multiple of eight",
			FS:       testFS(),
			Args:     []string{"-l", "7", "hello.txt"},
			WantErr:  "vsum: invalid number of bits: '7'\nTry 'vsum --help' for more information.\n",
			WantExit: 2,
		},
	}

	testutil.Run(t, newAlgorithm(testVarSize), tests)
}

func TestVariableSizeChecks(t *testing.T) {
	full := helloSHA512
	part := helloSHA512[:32]
	tiny := helloSHA512[:2]

	tests := []testutil.Case{
		{
			Name: "lines of different lengths each hash at their own",
			FS: sumsFS(
				checksumLine(full, "hello.txt"),
				checksumLine(part, "hello.txt"),
				checksumLine(tiny, "hello.txt"),
			),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\nhello.txt: OK\nhello.txt: OK\n",
		},
		{
			Name: "the line length wins over --length",
			FS:   sumsFS(checksumLine(part, "hello.txt")),
			Args: []string{"-c", "--length=8", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name: "a tagged line with the suffix",
			FS:   sumsFS("VAR-128 (hello.txt) = " + part),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name:     "a tagged line truncated without the suffix is refused",
			FS:       sumsFS(taggedLine("VAR", part, "hello.txt")),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "vsum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a tagged line whose suffix disagrees is refused",
			FS:       sumsFS("VAR-128 (hello.txt) = " + full),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "vsum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a tagged line with a suffix out of range is refused",
			FS:       sumsFS("VAR-1024 (hello.txt) = " + full),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "vsum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a digest longer than the maximum is refused",
			FS:       sumsFS(strings.Repeat("0", 130) + "  hello.txt"),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "vsum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name: "a tagged line with the one-byte suffix",
			FS:   sumsFS("VAR-8 (hello.txt) = " + tiny),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name:     "a tagged line with a zero suffix is refused",
			FS:       sumsFS("VAR-0 (hello.txt) = " + full),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "vsum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a line with no digest is refused",
			FS:       sumsFS("  hello.txt", taggedLine("VAR", "", "hello.txt")),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "vsum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a digest in an odd number of characters is refused",
			FS:       sumsFS(helloSHA512[:63] + "  hello.txt"),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "vsum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a tagged line with a suffix which isn't a number",
			FS:       sumsFS("VAR-xyz (hello.txt) = " + full),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "vsum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, newAlgorithm(testVarSize), tests)
}
