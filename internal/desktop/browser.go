//go:build !windows || (!amd64 && !arm64)

// Package desktop hosts the standalone viewer on 64-bit Windows.
package desktop

import "context"

const Supported = false

func AttachTerminal(bool)                       {}
func ShowError(error)                           {}
func Run(context.Context, string, string) error { return nil }
