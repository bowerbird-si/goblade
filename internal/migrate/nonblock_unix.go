//go:build unix

package migrate

import "syscall"

const nonblock = syscall.O_NONBLOCK

const directoryOnly = syscall.O_DIRECTORY
