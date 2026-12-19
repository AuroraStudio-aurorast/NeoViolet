//go:build !darwin && !linux && !windows

package mpv

import "os/exec"

const executableName = "mpv"
const supported = false

func launch(*exec.Cmd) (transport, error) { return nil, errPlatform }
