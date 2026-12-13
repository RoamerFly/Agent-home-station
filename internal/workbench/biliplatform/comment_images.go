package biliplatform

import (
	"maps"
	"net/url"
	"slices"
	"strings"
)

// CommentImages returns stable attachment identities, never signed queries.
// Missing / invalid sources remain visible as incomplete to the workbench.
func CommentImages(content map[string]any) ([]string, bool) {
	var images []string
	missing := false
	seen := map[string]bool{}
	add := func(raw string) {
		u, err := CoverURL(raw)
		if err != nil || len(raw) > 1024 {
			missing = true
			return
		}
		u.Fragment, u.RawQuery, u.ForceQuery = "", "", false
		key := u.String()
		if !seen[key] {
			seen[key] = true
			images = append(images, key)
		}
	}
	pictures, ok := content["pictures"].([]any)
	if !ok && content["pictures"] != nil {
		missing = true
	}
	for _, v := range pictures {
		entry, _ := v.(map[string]any)
		raw, _ := entry["gif_url"].(string)
		if raw == "" {
			raw, _ = entry["img_src"].(string)
		}
		add(raw)
	}
	emotes, _ := content["emote"].(map[string]any)
	message, _ := content["message"].(string)
	for _, token := range slices.Sorted(maps.Keys(emotes)) {
		if token == "" || !strings.Contains(message, token) {
			continue
		}
		entry, _ := emotes[token].(map[string]any)
		raw, _ := entry["gif_url"].(string)
		if raw == "" {
			raw, _ = entry["url"].(string)
			u, err := url.Parse(raw)
			if err != nil || !strings.HasSuffix(strings.ToLower(u.Path), ".gif") {
				continue
			}
		}
		add(raw)
	}
	return images, missing
}
