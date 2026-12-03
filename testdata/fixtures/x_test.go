package fixtures

import "testing"

func TestX(t *testing.T) {
	if !Chained(true, true, true) {
		t.Fatal("Chained returned false")
	}
}
