//go:build unix

package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"syscall"
)

// maxQueue limits how many videos the queue takes.
const maxQueue = 5000

// connectMPV makes cmd start mpv with a connection for commands. The returned
// function has to be called once it has started, or failed to.
func connectMPV(cmd *exec.Cmd) (net.Conn, func(), error) {
	syscall.ForkLock.RLock()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, nil, err
	}
	ours, theirs := os.NewFile(uintptr(fds[0]), "ytgo"), os.NewFile(uintptr(fds[1]), "mpv")
	started := func() {
		ours.Close()
		theirs.Close()
	}
	conn, err := net.FileConn(ours)
	if err != nil {
		started()
		return nil, nil, err
	}
	// mpv quits when the connection is closed. It gets both ends to keep
	// playing after ytgo exits.
	const firstExtra = 3 // file descriptor
	cmd.ExtraFiles = []*os.File{theirs, ours}
	cmd.Args = append(cmd.Args, fmt.Sprintf("--input-ipc-client=fd://%d", firstExtra))
	return conn, started, nil
}

// ownSession keeps cmd running when the terminal closes.
func ownSession(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
