//go:build !darwin && !linux && !windows

package main

func freeSpace(string) (int64, bool) { return 0, false }

func isDiskFull(error) bool { return false }
