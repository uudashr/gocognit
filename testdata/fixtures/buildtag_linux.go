//go:build linux

package fixtures

// BuildTag is duplicated under a mutually exclusive build tag.
func BuildTag() int {
	if true {
		return 1
	}

	return 0
}
