//go:build !unix

package main

// lockFile does nothing, as the standard library has no locks here.
func lockFile(string) (unlock func(), err error) { return func() {}, nil }
