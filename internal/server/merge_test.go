package server

import "testing"

func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{512: "512 B", 2048: "2.0 KB", 5 << 20: "5.0 MB"}
	for n, expected := range cases {
		if got := humanBytes(n); got != expected {
			t.Fatalf("%d => %s, want %s", n, got, expected)
		}
	}
}
