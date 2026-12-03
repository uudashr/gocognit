package fixtures

import "iter"

// For pins a C-style for loop.
func For(n int) int {
	total := 0
	for i := 0; i < n; i++ {
		total += i
	}

	return total
}

// RangeInt pins a range over integers.
func RangeInt(n int) int {
	total := 0
	for i := range n {
		total += i
	}

	return total
}

// RangeFunc pins a range over an iterator function.
func RangeFunc(seq iter.Seq[int]) int {
	total := 0
	for v := range seq {
		total += v
	}

	return total
}

// Labels pins a labelled break and continue.
func Labels(n int) int {
	total := 0

outer:
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if j == 2 {
				continue outer
			}

			if i == 3 {
				break outer
			}

			total++
		}
	}

	return total
}

// GoFunc pins a goroutine function literal.
func GoFunc(n int) {
	go func() {
		if n > 0 {
			n--
		}
	}()
}
