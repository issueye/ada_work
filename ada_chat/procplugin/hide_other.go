//go:build !windows

package procplugin

import "os/exec"

func hideProcessWindow(_ *exec.Cmd) {}
