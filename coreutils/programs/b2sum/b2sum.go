// Package b2sum implements the GNU b2sum utility.
//
// It writes the BLAKE2b digest of each operand to the standard output, or
// verifies the checksum lines read from them when -c is given. The standard
// input is used when no operand is given, and also when an operand is "-".
//
// The options, the lines it writes and the checksum files it parses follow
// the other {prog}sum utilities through internal/digest, which also takes the
// per-line digest length of the verification and the --length option of the
// output.
package b2sum

import (
	"context"
	"fmt"
	"strconv"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/digest"
	"charm.land/turtle/coreutils/internal/stdopts"
)

const (
	prog = "b2sum"

	// tag names the algorithm on a BSD style line, which carries a "-bits"
	// suffix for any digest shorter than the maximum.
	tag = "BLAKE2b"

	maxBits     = 512
	defaultBits = maxBits
)

const usage = `Usage: b2sum [OPTION]... [FILE]...
Print or check BLAKE2b (512-bit) checksums.

With no FILE, or when FILE is -, read standard input.

  -b, --binary
         read in binary mode
  -c, --check
         read checksums from the FILEs and check them
      --ignore-missing
         don't fail or report status for missing files
  -l, --length=BITS
         digest length in bits; must not exceed the max for the
         blake2 algorithm and must be a multiple of 8
      --quiet
         don't print OK for each successfully verified file
      --status
         don't output anything, status code shows success
      --strict
         exit non-zero for improperly formatted checksum lines
      --tag
         create a BSD-style checksum
  -t, --text
         read in text mode (default)
  -w, --warn
         warn about improperly formatted checksum lines
  -z, --zero
         end each output line with NUL, not newline
` + stdopts.Tail

// algorithm is the utility: BLAKE2b with a digest size which --length picks,
// up to the full 512 bits, sharing everything else with the {prog}sum
// utilities.
var algorithm = digest.Algorithm{
	Name:    prog,
	Tag:     tag,
	Usage:   usage,
	MaxSize: blake2bMaxSize,
	NewSize: NewHash,
	SizeOptions: []digest.SizeOption{{
		Long:   "length",
		Short:  'l',
		Valued: true,
		Set:    setBits,
	}},
}

// setBits takes the digest length of --length in bits, last value winning.
// Zero asks for the default size, which GNU maps back to the maximum; the
// rest must be a multiple of 8 up to that maximum.
func setBits(size *int, value string) error {
	bits, err := strconv.Atoi(value)
	if err != nil || bits < 0 || bits > maxBits || bits%8 != 0 {
		return fmt.Errorf("invalid number of bits: '%s'", value)
	}
	if bits == 0 {
		bits = defaultBits
	}
	*size = bits / 8
	return nil
}

// Prog is the b2sum core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

var (
	_ coreutils.Program = (*Prog)(nil)
	_ coreutils.NewFunc = New
)

// Run writes the BLAKE2b digest of each operand, or verifies the checksums
// given by -c. Long operations are interrupted when ctx is done, returning
// the context error as it is.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	return algorithm.Run(ctx, p.Runtime, args)
}
