//go:build windows && !amd64

package main

// The raw COM and struct layouts (focus.go's by-pointer VARIANT, hook.go's
// INPUT padding, ...) follow the x64 ABI. On other architectures they would
// compile and then corrupt memory at run time, so the build stops here
// instead.
var _ = sayuwImeSupportsOnlyWindowsAmd64
