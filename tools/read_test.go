package tools

import "testing"

func TestReadFileRangeDefaultsIncludeFirstLine(t *testing.T) {
	start, end, toEnd, err := readFileRange(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if start != 0 || end != 100 || toEnd {
		t.Fatalf("expected zero-based range [0,100), got start=%d end=%d toEnd=%v", start, end, toEnd)
	}
}

func TestReadFileRangeSupportsAllRemainingLines(t *testing.T) {
	start, _, toEnd, err := readFileRange(2, -1)
	if err != nil {
		t.Fatal(err)
	}
	if start != 1 || !toEnd {
		t.Fatalf("expected reading from index 1 to EOF, got start=%d toEnd=%v", start, toEnd)
	}
}

func TestReadFileRangeRejectsInvalidNegativeCount(t *testing.T) {
	if _, _, _, err := readFileRange(1, -2); err == nil {
		t.Fatal("expected n_rows below -1 to fail")
	}
}
