//go:build !unix

package main

import (
	"errors"
	"net"
	"os/exec"
)

// connectMPV is not supported here, so there is no progress to show or resume.
func connectMPV(*exec.Cmd) (net.Conn, func(), error) {
	return nil, nil, errors.ErrUnsupported
}
