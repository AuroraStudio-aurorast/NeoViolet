package mpv

import (
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

const executableName = "mpv.exe"
const supported = true

// mpv expects the server end of an already connected, overlapped pipe.
// Only the child inherits that handle. The random name never enters argv.
func launch(cmd *exec.Cmd) (transport, error) {
	name, err := windows.UTF16PtrFromString(`\\.\pipe\neoviolet-` + rand.Text())
	if err != nil {
		return nil, err
	}
	server, err := windows.CreateNamedPipe(name,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_MESSAGE|windows.PIPE_READMODE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 65536, 65536, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("create mpv pipe: %w", err)
	}
	defer func() { _ = windows.CloseHandle(server) }()
	client, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, fmt.Errorf("connect mpv pipe: %w", err)
	}
	conn := os.NewFile(uintptr(client), "mpv-parent")
	if err := windows.SetHandleInformation(server, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		_ = conn.Close()
		return nil, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(server)}}
	// The SMTC option is Windows-specific. Older Unix builds reject it.
	cmd.Args = append(cmd.Args, "--media-controls=no", fmt.Sprintf("--input-ipc-client=handle://%d", server))
	if err := cmd.Start(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}
