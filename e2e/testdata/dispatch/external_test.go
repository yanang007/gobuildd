package big_test

import (
	"testing"

	"example.com/big"
)

func TestExternal(t *testing.T) {
	if got := big.Sum(3); got != 3 {
		t.Fatal(got)
	}
}
