package game

import "testing"

func TestNumber(t *testing.T) {
	for in, want := range map[string]int64{
		"740": 740, " 740 ": 740, "= 740": 740, "=740": 740, "1,234": 1234, "1 234 567": 1234567,
		"-12": -12, "007": 7, "0": 0,
	} {
		if got, ok := Number(in); !ok || got != want {
			t.Errorf("Number(%q) = %d, %v, want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "=", "-", "--1", "+5", "740!", "12, 15", "1 2 3", "1,23", ",123", "1234,567",
		"7e2", "lol 7", "3.5", "99999999999999999999", "1,234 567", "0000000000000000000000000000000000001"} {
		if got, ok := Number(in); ok {
			t.Errorf("Number(%q) = %d, want it refused", in, got)
		}
	}
}
