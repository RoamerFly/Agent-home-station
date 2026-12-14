package bot

import "testing"

func TestTextDeliveryKeyScopes(t *testing.T) {
	seen := map[string]bool{}
	for _, test := range []struct {
		account, thread, trace string
		bubble                 int
	}{
		{"main", "friend", "event1", 2}, {"second", "friend", "event1", 2},
		{"main", "other", "event1", 2}, {"main", "friend", "event", 12},
		{"main", "friend", "event1", 3}, {"main", "friend", "event1", -1},
		{"main", "one/two", "three", 0}, {"main", "one", "two/three", 0},
	} {
		key := textDeliveryKey(test.account, test.thread, test.trace, test.bubble)
		if seen[key] || key != textDeliveryKey(test.account, test.thread, test.trace, test.bubble) || len(key) != 52 {
			t.Fatalf("ambiguous or unstable key: %+v", test)
		}
		seen[key] = true
	}
}
