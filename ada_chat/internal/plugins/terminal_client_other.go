//go:build !windows

package plugins

import "os/exec"

func configureTerminalCmd(_ *exec.Cmd) {}
