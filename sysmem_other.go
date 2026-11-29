//go:build !windows && !linux

package main

// totalMemory is unknown on this OS; memoryPlan falls back to safe defaults.
func totalMemory() uint64 { return 0 }
