package big_test

import (
	"testing"

	"example.com/big"
)

func TestData(t *testing.T) {
	if big.Data == "" {
		t.Fatal("no embedded data")
	}
}
