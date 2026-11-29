package big

import "testing"

func TestSum(t *testing.T) {
	if got := Sum(10); got != 45 {
		t.Fatal(got)
	}
}
