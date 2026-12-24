//go:build !linux

package main

import "time"

// Per-thread CPU time is only needed inside the cluster, which runs Linux.
func threadCPU() time.Duration  { panic("live serve needs Linux") }
func processCPU() time.Duration { panic("live serve needs Linux") }
