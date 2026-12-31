//go:build !unix

package main

import (
	"errors"
	"net"
	"os/exec"
)

// maxQueue limits how many videos the queue takes. All of them have to fit into
// one command line.
const maxQueue = 500

// connectMPV is not supported here, so there is no progress to show or resume.
func connectMPV(*exec.Cmd) (net.Conn, func(), error) {
	return nil, nil, errors.ErrUnsupported
}

// ownSession is not needed here.
func ownSession(*exec.Cmd) {}
