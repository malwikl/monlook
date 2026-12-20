//go:build linux && distroless

package main

import (
	"log"
	"os"
	"strconv"
	"syscall"
)

func init() {
	value := os.Getenv("UMASK")
	if value == "" {
		value = "027"
	}
	mask, err := strconv.ParseUint(value, 8, 9)
	if err != nil {
		log.Fatalf("invalid octal UMASK: %q", value)
	}
	syscall.Umask(int(mask))
}
