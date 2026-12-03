package fixtures

// Switch pins the plain switch increment.
func Switch(n int) int {
	switch n {
	case 1:
		return 1
	default:
		return 0
	}
}

// TypeSwitch pins a type switch with an Assign guard.
func TypeSwitch(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case string:
		return len(x)
	}

	return 0
}

// TypeSwitchInit pins a type switch with both an Init statement and an Assign
// guard.
func TypeSwitchInit(v any) string {
	switch n := 1; x := v.(type) {
	case int:
		_ = n
		return "int"
	case string:
		return x
	default:
		return "other"
	}
}

// Select pins the select statement increment.
func Select(ch chan int) int {
	select {
	case v := <-ch:
		return v
	default:
		return -1
	}
}
