package fixtures

//gocognit:ignore
func Ignored(n int) int {
	if n > 0 {
		if n > 1 {
			return 1
		}
	}

	return 0
}

// Documented mentions gocognit in its doc comment, but only a bare
// //gocognit:ignore directive suppresses a function.
func Documented(n int) int {
	if n > 0 {
		return 1
	}

	return 0
}
