package biliplatform

const (
	CleanupRelationPath = "/x/space/wbi/acc/relation"
	CleanupBlockPath    = "/x/relation/modify"
)

// An outgoing block is in relation. Only the reverse record, addressed to
// the signed-in viewer, can establish a block by the comment author.
func CleanupRelation(data map[string]any, viewer, author string) string {
	outgoing := biliMap(data["relation"])
	reverse := biliMap(data["be_relation"])
	matches := func(record map[string]any, expected string) bool {
		mid := biliString(record["mid"])
		// Bilibili represents a neutral relationship as mid=0, attribute=0.
		return mid == expected || (mid == "" || mid == "0") && biliString(record["attribute"]) == "0"
	}
	if !matches(outgoing, author) || !matches(reverse, viewer) {
		return "unknown"
	}
	switch biliString(reverse["attribute"]) {
	case "128":
		return "blocked"
	case "0", "1", "2", "6":
		return "unmarked"
	default:
		return "unknown"
	}
}
