package access

import "testing"

func TestAllowed(t *testing.T) {
	cases := []struct {
		name string
		user string
		acl  ChunkACL
		want bool
	}{
		{"guest_public", "guest", ChunkACL{Public: true}, true},
		{"guest_finance", "guest", ChunkACL{Finance: true}, false},
		{"finance_finance", "finance", ChunkACL{Finance: true}, true},
		{"finance_eng", "finance", ChunkACL{Engineering: true}, false},
		{"exec_legal", "executive", ChunkACL{Legal: true}, true},
		{"eng_multi", "engineer", ChunkACL{Public: true, Engineering: true}, true},
		{"empty_acl", "guest", ChunkACL{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := Personas[tc.user]
			if got := Allowed(u, tc.acl); got != tc.want {
				t.Fatalf("Allowed(%s)=%v want %v", tc.user, got, tc.want)
			}
		})
	}
}
