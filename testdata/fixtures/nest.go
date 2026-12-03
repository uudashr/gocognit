package fixtures

// Nest pins nesting increments versus non-nesting increments: an else-if adds
// 1 without adding nesting, while a nested if adds its nesting depth.
func Nest(n int) int {
	if n > 0 {
		if n > 1 {
			return 1
		} else if n < -1 {
			return -1
		} else {
			return 0
		}
	} else {
		if n == 0 {
			return 2
		}
	}

	return 3
}
