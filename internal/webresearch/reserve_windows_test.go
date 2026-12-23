package webresearch

import "testing"

func TestBrowserSessionBudget(t *testing.T) {
	release, ok := reserveBrowser()
	if !ok {
		t.Fatal("initial reservation failed")
	}
	defer release()
	if duplicate, ok := reserveBrowser(); ok {
		duplicate()
		t.Fatal("concurrent browser allowed")
	}
}
