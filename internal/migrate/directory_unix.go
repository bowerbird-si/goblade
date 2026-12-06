//go:build unix

package migrate

import "syscall"

const directoryOnly = syscall.O_DIRECTORY
