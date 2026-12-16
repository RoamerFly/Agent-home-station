package bilibili

import "testing"

func TestReviewEligibility(t *testing.T) {
	r := func(id, author, root, parent string) map[string]any {
		return map[string]any{
			"action":   "0",
			"rpid_str": id, "mid": author, "root_str": root, "parent_str": parent, "content": map[string]string{"message": "text" + id},
		}
	}
	s := Snapshot{Checked: 1, Roots: []map[string]any{r("1", "2", "0", "0"), r("2", "2", "0", "0"), r("3", "1", "0", "0"), r("4", "", "0", "0"), r("5", "3", "0", "0")}, Threads: map[string][]map[string]any{
		"1": {r("11", "1", "1", "0"), r("12", "2", "1", "11"), r("13", "3", "1", "11"), r("14", "1", "1", "12")},
		"2": {r("21", "3", "2", "2")},
		"3": {r("31", "4", "3", "0")},
		"5": {r("51", "", "5", "5")},
	}}
	s.Liked = map[string]bool{"21": true}
	set, err := s.Review("1")
	if len(set.Reactions) != 9 || set.Reactions[0].ID != "1" || !set.Reactions[1].Own || set.Reactions[6].ID != "21" || !set.Reactions[6].Liked {
		t.Fatal("reaction candidates must include answered comments and replies between guests", set.Reactions)
	}
	if err != nil || set.Unknown != 2 || len(set.Items) != 3 {
		t.Fatal(set, err)
	}
	if set.Items[0].ID != "13" || set.Items[0].RootText != "text1" || set.Items[1].ID != "2" || set.Items[2].ID != "31" {
		t.Fatal(set.Items)
	}
}
