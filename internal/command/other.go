//go:build !windows

package command

import "os/exec"

func Hide(*exec.Cmd) {}
