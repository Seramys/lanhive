//go:build !windows

package setup

// processAlive is unused off Windows; the purge helper there just removes.
func processAlive(pid int) bool { return false }
