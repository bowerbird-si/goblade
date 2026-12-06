//go:build !unix

package rootfs

// Nonblock prevents a raced FIFO replacement from blocking OpenFile on Unix.
const Nonblock = 0
