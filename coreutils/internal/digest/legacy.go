package digest

import (
	"context"
	"io"
)

// Legacy is one of the 16-bit checksums which print a block count next to the
// checksum, as sum and the sysv and bsd algorithms of cksum do.
type Legacy struct {
	// Sum returns the checksum of r and the number of bytes read from it,
	// checking ctx as it goes.
	Sum func(ctx context.Context, r io.Reader) (uint32, int64, error)

	// Block is the size of the blocks which the utilities count.
	Block int64

	// Padded tells whether the fields take the five columns of the BSD
	// output, which the System V one leaves unpadded.
	Padded bool
}

// The two legacy checksums: the BSD one which sum prints by default and the
// System V one which sum -s and its cksum equivalent print.
var (
	BSD  = Legacy{Sum: bsdSum, Block: 1024, Padded: true}
	SysV = Legacy{Sum: sysvSum, Block: 512}
)

// Blocks returns the number of blocks of the algorithm which size bytes take,
// which rounds a partial block up.
func (l Legacy) Blocks(size int64) uint64 {
	return uint64((size + l.Block - 1) / l.Block)
}

// bsdSum returns the BSD checksum of r and its size, which rotates the sum
// right by one bit for every byte it adds, within 16 bits.
func bsdSum(ctx context.Context, r io.Reader) (uint32, int64, error) {
	var sum uint32
	size, err := Stream(ctx, r, func(b []byte) {
		for _, x := range b {
			sum = (sum>>1 | (sum&1)<<15) + uint32(x)
			sum &= 0xffff
		}
	})
	if err != nil {
		return 0, 0, err
	}
	return sum, size, nil
}

// sysvSum returns the System V checksum of r and its size, which folds the
// plain sum of the bytes into 16 bits.
func sysvSum(ctx context.Context, r io.Reader) (uint32, int64, error) {
	var sum uint32
	size, err := Stream(ctx, r, func(b []byte) {
		for _, x := range b {
			sum += uint32(x)
		}
	})
	if err != nil {
		return 0, 0, err
	}
	sum = (sum & 0xffff) + (sum >> 16)
	sum = (sum & 0xffff) + (sum >> 16)
	return sum, size, nil
}
