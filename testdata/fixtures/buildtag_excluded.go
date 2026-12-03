//go:build !fixtures_buildtag

package fixtures

// BuildTag is duplicated under a mutually exclusive build tag. The tag is a
// custom one that nobody sets, so the file set does not depend on GOOS.
func BuildTag() int {
	if false {
		return 2
	}

	return 0
}
