//go:build wasip1

package internal

import "unsafe"

//go:wasmimport klados_host host_call
func rawHostCall(methodPtr, methodLen, reqPtr, reqLen uint32) uint32

//go:wasmimport klados_host host_read_response
func rawHostReadResponse(bufPtr, bufLen uint32)

//go:wasmimport klados_host host_log
func rawHostLog(level, msgPtr, msgLen uint32)

// allocs keeps every buffer handed to the host alive until the host frees it.
// Go's collector does not move objects, so a buffer's address is stable.
var allocs = map[uint32][]byte{}

// Alloc implements plugin_alloc.
func Alloc(size uint32) uint32 {
	if size == 0 {
		size = 1
	}
	buf := make([]byte, size)
	ptr := uint32(uintptr(unsafe.Pointer(&buf[0])))
	allocs[ptr] = buf
	return ptr
}

// Free implements plugin_free.
func Free(ptr, _ uint32) {
	delete(allocs, ptr)
}

// Take returns the bytes of an input buffer the host allocated and wrote. The
// host frees it after the export returns.
func Take(ptr, length uint32) []byte {
	buf, ok := allocs[ptr]
	if !ok {
		return nil
	}
	if int(length) > len(buf) {
		length = uint32(len(buf))
	}
	return buf[:length]
}

// Return hands data to the host as a packed (ptr << 32 | len) result; the
// host frees it with plugin_free after copying it out.
func Return(data []byte) uint64 {
	if len(data) == 0 {
		return 0
	}
	ptr := Alloc(uint32(len(data)))
	copy(allocs[ptr], data)
	return uint64(ptr)<<32 | uint64(len(data))
}

// Call invokes a host method with a JSON request and returns the JSON response.
func Call(method string, reqJSON []byte) []byte {
	methodBytes := []byte(method)
	var reqPtr, reqLen uint32
	if len(reqJSON) > 0 {
		reqPtr = uint32(uintptr(unsafe.Pointer(&reqJSON[0])))
		reqLen = uint32(len(reqJSON))
	}
	respLen := rawHostCall(uint32(uintptr(unsafe.Pointer(&methodBytes[0]))), uint32(len(methodBytes)), reqPtr, reqLen)
	if respLen == 0 {
		return nil
	}
	out := make([]byte, respLen)
	rawHostReadResponse(uint32(uintptr(unsafe.Pointer(&out[0]))), respLen)
	return out
}

// Log sends one log line to the host.
func Log(level uint32, msg string) {
	if msg == "" {
		return
	}
	b := []byte(msg)
	rawHostLog(level, uint32(uintptr(unsafe.Pointer(&b[0]))), uint32(len(b)))
}
