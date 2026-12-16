//go:build !unix

package truncate

// oNonblock is zero where there are no FIFOs to block on.
const oNonblock = 0
