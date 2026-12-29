//go:build darwin || linux

package mpv

import (
	"net"
	"os"
	"os/exec"
	"syscall"
)

const executableName = "mpv"
const supported = true

// A private inherited socket avoids a filesystem endpoint and dies with the parent.
func launch(cmd *exec.Cmd) (transport, error) {
	syscall.ForkLock.RLock()
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(pair[0])
		syscall.CloseOnExec(pair[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	local := os.NewFile(uintptr(pair[0]), "mpv-parent")
	child := os.NewFile(uintptr(pair[1]), "mpv-child")
	defer func() { _ = local.Close(); _ = child.Close() }()
	conn, err := net.FileConn(local)
	if err != nil {
		return nil, err
	}
	cmd.ExtraFiles = []*os.File{child}
	cmd.Args = append(cmd.Args, "--input-ipc-client=fd://3")
	if err := cmd.Start(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}
