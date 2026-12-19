//go:build !unix

package media

import "os"

// On Windows, closing a pipe already cancels outstanding I/O.
func interruptiblePipe(input *os.File) (*os.File, error) { return input, nil }
