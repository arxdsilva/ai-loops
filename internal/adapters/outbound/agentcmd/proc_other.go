//go:build !unix

package agentcmd

import "os/exec"

// graceful leaves the default: cancelling kills the agent process.
func graceful(*exec.Cmd) (reap func()) { return func() {} }

// isolate has nothing to add: cancelling kills the process.
func isolate(*exec.Cmd) (reap func()) { return func() {} }
