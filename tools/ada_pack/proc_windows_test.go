//go:build windows

package main

import "testing"

func TestCommandHidesWindow(t *testing.T) {
	cmd := command("git", "status")
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow {
		t.Fatalf("command() 未设 HideWindow: %+v", cmd.SysProcAttr)
	}
}
