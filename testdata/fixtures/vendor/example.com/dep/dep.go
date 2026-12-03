package dep

// Value exists so the CLI's directory walk sees a vendored package.
func Value() int {
	if true {
		return 1
	}

	return 0
}
