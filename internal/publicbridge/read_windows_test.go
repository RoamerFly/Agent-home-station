package publicbridge

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestPublicArguments(t *testing.T) {
	args, err := arguments(Web, json.RawMessage(`{"operation":"search","query":"-example","offset":70,"limit":11,"count":83,"timeout_seconds":45}`))
	if err != nil || !slices.Equal(args, []string{"search", "--offset", "70", "--limit", "11", "--count", "83", "--timeout-seconds", "45", "--", "-example"}) {
		t.Fatal(args, err)
	}
	args, err = arguments(Web, json.RawMessage(`{"operation":"research","research":{"query":"needle","limit":90}}`))
	if err != nil || !slices.Equal(args, []string{"research", `{"query":"needle","limit":90}`}) {
		t.Fatal(args, err)
	}
	for _, bad := range []string{`{"operation":"research","research":{},"limit":50}`, `{"operation":"research"}`, `{"operation":"search","research":{}}`, `{"operation":"read","url":"file:///test.txt"}`, `{"operation":"read","url":"https://user:password@example.org/"}`, `{"operation":"discover","url":"https://example.org/","timeout_seconds":40}`} {
		if _, e := arguments(Web, json.RawMessage(bad)); e == nil {
			t.Fatal(bad)
		}
	}
}
