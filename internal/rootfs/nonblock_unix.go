//go:build unix

package rootfs

import "syscall"

// Nonblock prevents a raced FIFO replacement from blocking OpenFile on Unix.
const Nonblock = syscall.O_NONBLOCK
