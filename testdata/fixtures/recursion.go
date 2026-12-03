package fixtures

// SelfRecursive calls itself directly.
func SelfRecursive(n int) int {
	if n <= 0 {
		return 0
	}

	return SelfRecursive(n - 1)
}

// MutualA and MutualB form a mutually recursive pair.
func MutualA(n int) int {
	if n <= 0 {
		return 0
	}

	return MutualB(n - 1)
}

// MutualB recurses back into MutualA.
func MutualB(n int) int {
	if n <= 0 {
		return 0
	}

	return MutualA(n - 1)
}

// Counter is a receiver type whose method recurses through the receiver.
type Counter struct {
	n int
}

// Step calls itself through the receiver.
func (c *Counter) Step() int {
	if c.n <= 0 {
		return 0
	}

	c.n--

	return c.Step()
}

// GenericRecursive recurses through an explicit type instantiation.
func GenericRecursive[T any](items []T) []T {
	if len(items) == 0 {
		return nil
	}

	return GenericRecursive[T](items[1:])
}
