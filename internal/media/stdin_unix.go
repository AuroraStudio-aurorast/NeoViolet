//go:build unix

package media

import (
	"os"
	"syscall"
)

// Go may inherit a blocking stdin that cannot be interrupted by File.Close.
// Give the runtime a nonblocking duplicate so it can poll and wake the reader.
// The application consumes this pipe exactly once.
func interruptiblePipe(input *os.File) (*os.File, error) {
	defer func() { _ = input.Close() }()
	original := int(input.Fd())
	syscall.ForkLock.RLock()
	fd, err := syscall.Dup(original)
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), input.Name()), nil
}
