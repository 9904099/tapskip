//go:build windows

package native

import (
	"testing"
	"unsafe"
)

func TestWindowsInputRecordLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("project target is windows/amd64")
	}
	var k struct {
		kind      uint32
		_         uint32
		vk        uint16
		scan      uint16
		keyflags  uint32
		time      uint32
		_         uint32
		extraInfo uintptr
		tail      [8]byte
	}
	if unsafe.Sizeof(k) != 40 || unsafe.Offsetof(k.vk) != 8 || unsafe.Offsetof(k.scan) != 10 || unsafe.Offsetof(k.keyflags) != 12 || unsafe.Offsetof(k.extraInfo) != 24 {
		t.Fatalf("bad INPUT layout: size=%d vk=%d scan=%d flags=%d extra=%d", unsafe.Sizeof(k), unsafe.Offsetof(k.vk), unsafe.Offsetof(k.scan), unsafe.Offsetof(k.keyflags), unsafe.Offsetof(k.extraInfo))
	}
}
