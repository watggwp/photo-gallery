package main

import (
	"syscall"
	"unsafe"
)

// totalMemory returns the machine's physical RAM in bytes (0 if unknown).
func totalMemory() uint64 {
	type memoryStatusEx struct {
		Length, MemoryLoad                     uint32
		TotalPhys, AvailPhys                   uint64
		TotalPageFile, AvailPageFile           uint64
		TotalVirtual, AvailVirtual, AvailExtra uint64
	}
	var m memoryStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	if r, _, _ := proc.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0
	}
	return m.TotalPhys
}
