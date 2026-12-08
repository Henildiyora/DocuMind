package chat

import "testing"

func TestValidateCitations(t *testing.T) {
	in := "See [1] and [9] plus [2]."
	got := ValidateCitations(in, 2)
	want := "See [1] and  plus [2]."
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
