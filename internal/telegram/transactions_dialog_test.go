package telegram

import "testing"

func TestParseMoneyCents(t *testing.T) {
	tests := []struct {
		input string
		want  int64
		ok    bool
	}{
		{"3000", 300000, true},
		{"149,90", 14990, true},
		{" 149.9 ", 14990, true},
		{"0,01", 1, true},
		{"92233720368547758.07", 9223372036854775807, true},
		{"92233720368547758.08", 0, false},
		{"0", 0, false},
		{"-800", 0, false},
		{"1.005", 0, false},
		{"1,2.3", 0, false},
		{"NaN", 0, false},
		{"", 0, false},
	}
	for _, tt := range tests {
		got, err := parseMoneyCents(tt.input)
		if tt.ok {
			if err != nil || got != tt.want {
				t.Errorf("parseMoneyCents(%q) = %d, %v; want %d", tt.input, got, err, tt.want)
			}
		} else if err == nil {
			t.Errorf("parseMoneyCents(%q) accepted invalid input", tt.input)
		}
	}
}
