//go:build windows

package fixtures

// BuildTag is duplicated under a mutually exclusive build tag.
func BuildTag() int {
	if false {
		return 2
	}

	return 0
}
