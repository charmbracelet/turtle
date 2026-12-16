//go:build unix

package truncate

import "syscall"

// oNonblock keeps opening a FIFO without a reader from blocking, like GNU.
const oNonblock = syscall.O_NONBLOCK
