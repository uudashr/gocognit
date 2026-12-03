package fixtures

import _ "unsafe"

// Stub has no body. gc rejects a body-less declaration in a pure-Go package,
// so //go:linkname (the usual mechanism for externally implemented functions)
// keeps this file compiling; the declaration still exists for analysis.
//
//go:linkname Stub fixtures.Stub
func Stub()
