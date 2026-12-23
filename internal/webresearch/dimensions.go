package webresearch

import (
	"regexp"
	"strconv"
	"strings"
)

var dimensions = regexp.MustCompile(`(?i)(\d{1,5}(?:\.\d+)?)\s*(mm|cm|毫米|厘米)?\s*[x×*]\s*(\d{1,5}(?:\.\d+)?)\s*(mm|cm|毫米|厘米)`)
var singleSize = regexp.MustCompile(`(?i)(\d{1,5}(?:\.\d+)?)\s*(mm|cm|毫米|厘米)`)

func millimetres(value, unit string) float64 {
	x, _ := strconv.ParseFloat(value, 64)
	if strings.EqualFold(unit, "cm") || unit == "厘米" {
		return 10 * x
	}
	return x
}
func edges(m []string) (float64, float64) {
	unit := m[2]
	if unit == "" {
		unit = m[4]
	}
	a, b := millimetres(m[1], unit), millimetres(m[3], m[4])
	return min(a, b), max(a, b)
}

// Missing dimensions never prove a match. Avoid discarding a multi-size listing
// because the first size in its title is different from the target.
func dimensionCheck(query, title string) string {
	pair := dimensions.FindStringSubmatch(query)
	if pair == nil {
		return ""
	}
	short, long := edges(pair)
	if short == 0 {
		return ""
	}
	pairs := dimensions.FindAllStringSubmatch(title, -1)
	for _, p := range pairs {
		a, b := edges(p)
		if a == short && b == long {
			return "listed_size"
		}
	}
	if len(pairs) > 0 {
		return "size_conflict"
	}
	sizes := singleSize.FindAllStringSubmatch(title, -1)
	if len(sizes) == 1 {
		v := millimetres(sizes[0][1], sizes[0][2])
		if v < short || v > long {
			return "possible_conflict"
		}
	}
	return "unknown"
}
func fitsIntent(query string, it Item) bool {
	if it.Size == "size_conflict" || it.Size == "possible_conflict" {
		return false
	}
	if strings.Contains(query, "满钻") || strings.Contains(strings.ToLower(query), "full rhinestone") {
		title := strings.ToLower(it.Title)
		for _, k := range []string{"mesh", "organza", "sequin", "网纱", "亮片", "镂空"} {
			if strings.Contains(title, k) && !strings.Contains(strings.ToLower(query), k) && !strings.Contains(title, "满钻") && !strings.Contains(title, "full rhinestone") {
				return false
			}
		}
	}
	return true
}
