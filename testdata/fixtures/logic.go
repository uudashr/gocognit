package fixtures

// Chained pins one increment for a single && sequence.
func Chained(a, b, c bool) bool {
	if a && b && c {
		return true
	}

	return false
}

// Mixed pins increments for each change of logical operator.
func Mixed(a, b, c, d bool) bool {
	return a && b || c || d && a
}

// Parenthesized pins the binary-expression accounting through nested
// parentheses.
func Parenthesized(a, b, c, d bool) bool {
	if (a && (b || c)) && (d || (a && b)) {
		return true
	}

	return false
}
