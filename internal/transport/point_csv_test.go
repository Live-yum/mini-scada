package transport

import "testing"

func TestCSVFormulaSafety(t *testing.T) {
	cases := map[string]string{"=1+1": "'=1+1", "  +42": "'  +42", "\tvalue": "'\tvalue", "normal": "normal", "-1": "'-1"}
	for input, want := range cases {
		if got := csvSafe(input); got != want {
			t.Errorf("%q: got %q, want %q", input, got, want)
		}
	}
}
