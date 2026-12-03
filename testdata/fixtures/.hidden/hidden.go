package hidden

// Hidden lives in a dot-directory so the CLI's directory walk sees it.
func Hidden(n int) int {
	if n > 0 {
		return 1
	}

	return 0
}
