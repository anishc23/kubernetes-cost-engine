package main

import (
	"syscall"
	"time"
)

const rusageThread = 1

func threadCPU() time.Duration  { return usage(rusageThread) }
func processCPU() time.Duration { return usage(syscall.RUSAGE_SELF) }

func usage(who int) time.Duration {
	var r syscall.Rusage
	if err := syscall.Getrusage(who, &r); err != nil {
		panic(err)
	}
	return time.Duration(r.Utime.Nano() + r.Stime.Nano())
}
