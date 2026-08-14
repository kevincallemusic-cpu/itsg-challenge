package http

import "runtime"

// stackTrace captures the current goroutine's stack for panic diagnostics.
//
// A fixed 8 KiB buffer is a deliberate trade: it is enough to see the frames that
// matter, and it cannot be turned into a memory-pressure vector by a panic in a
// deeply recursive call. runtime.Stack truncates rather than failing, which is the
// right behaviour when we are already in a degraded state.
func stackTrace() []byte {
	const bufferSize = 8 << 10 // 8 KiB
	buf := make([]byte, bufferSize)
	n := runtime.Stack(buf, false) // false: this goroutine only
	return buf[:n]
}
