//go:build unix

package migrate

import "syscall"

const nonblock = syscall.O_NONBLOCK
