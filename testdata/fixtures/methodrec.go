package fixtures

// Alpha and Beta form a mutually recursive pair of methods. A call such as
// Beta{}.Step(n) cannot be attributed from the source alone, so the syntactic
// recursion analysis misses the cycle while the type-aware one resolves it.
// Each Step also has one `if`, so both engines print it under -over 0 and the
// goldens pin the score difference (syntactic 1, exact 2).

// Alpha is one half of the mutually recursive method pair.
type Alpha struct{}

// Beta is the other half of the mutually recursive method pair.
type Beta struct{}

// Step recurses into Beta.Step.
func (a Alpha) Step(n int) int {
	if n <= 0 {
		return 0
	}

	return Beta{}.Step(n - 1)
}

// Step recurses into Alpha.Step.
func (b Beta) Step(n int) int {
	if n <= 0 {
		return 0
	}

	return Alpha{}.Step(n - 1)
}
