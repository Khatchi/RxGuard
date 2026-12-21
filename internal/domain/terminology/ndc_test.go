package terminology

import "testing"

func TestNormalizeNDC(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "4-4-2 format (Norvasc)", input: "0069-1530-66", want: "00069153066"},
		{name: "5-3-2 format (Augmentin)", input: "43598-006-20", want: "43598000620"},
		{name: "5-4-1 format (Plavix)", input: "63653-1171-1", want: "63653117101"},
		{name: "5-4-2 format already normalized", input: "00069-1530-66", want: "00069153066"},
		{name: "11-digit raw", input: "00069153066", want: "00069153066"},
		{name: "10-digit unhyphenated ambiguous", input: "0069153066", wantErr: true},
		{name: "empty", input: "", wantErr: true},
		{name: "alpha characters", input: "0069-153A-66", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeNDC(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %q", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeNDC(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}
