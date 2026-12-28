//go:build !linux

package main

import (
	"errors"
	"os"
)

// Outside Linux, Docker stores its data in a virtual machine.
func freeBytes(string) (uint64, error) { return 0, errors.New("not available") }

// Older Windows consoles print color codes as text.
func ansiReady(*os.File) bool {
	return os.PathSeparator == '/' || os.Getenv("WT_SESSION") != "" || os.Getenv("TERM") != "" || os.Getenv("TERM_PROGRAM") != ""
}
