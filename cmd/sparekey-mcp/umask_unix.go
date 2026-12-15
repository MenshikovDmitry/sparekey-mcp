//go:build unix

package main

import "syscall"

// Files sparekey creates (the database and its WAL) are for its own user only.
func init() { syscall.Umask(0o077) }
