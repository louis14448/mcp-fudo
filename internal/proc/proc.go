// Package proc runs a command in its own process group, so that the command
// and everything it started can be stopped together.
package proc

import (
	"os/exec"
	"syscall"
	"time"
)

// Isolate makes cmd the leader of a new process group. Call it before Start.
func Isolate(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// DieWithParent ends cmd when this program dies without having stopped it.
// The kernel ties this to the thread that starts cmd: the caller must hold
// runtime.LockOSThread from before Start until after Wait.
func DieWithParent(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}

// Terminate asks the group of a started cmd to stop.
func Terminate(cmd *exec.Cmd) { signal(cmd, syscall.SIGTERM) }

// Kill ends the group of a started cmd at once.
func Kill(cmd *exec.Cmd) { signal(cmd, syscall.SIGKILL) }

func signal(cmd *exec.Cmd, sig syscall.Signal) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, sig) // no such group: already gone
	}
}

// Alive tells whether a process of the group of cmd still runs.
func Alive(cmd *exec.Cmd) bool {
	return cmd.Process != nil && syscall.Kill(-cmd.Process.Pid, 0) == nil
}

// End stops what is left of the group: SIGTERM, then SIGKILL after grace.
// Call it after Wait, so that the leader itself is not waited for.
func End(cmd *exec.Cmd, grace time.Duration) {
	if !Alive(cmd) {
		return
	}
	Terminate(cmd)
	for deadline := time.Now().Add(grace); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if !Alive(cmd) {
			return
		}
	}
	Kill(cmd)
}
