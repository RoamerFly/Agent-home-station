package biliplatform

import "context"

// VideoCatalog holds only verified pages. Hosts may persist it privately
// between requests, but must publish it only after Next reports done.
type VideoCatalog struct {
	Items []WorkItem
	Known map[string]Metadata
	Total int64
}

const catalogSize = 50

func (c *VideoCatalog) Next(ctx context.Context, get Get, mid string, nav map[string]any) (bool, error) {
	offset := len(c.Items)
	if offset%catalogSize != 0 || offset != len(c.Known) || offset > 0 && int64(offset) >= c.Total {
		return false, ErrIncompleteList
	}
	page, err := Videos(ctx, get, mid, nav, offset/catalogSize+1, catalogSize, "")
	if err != nil {
		return false, err
	}
	if offset > 0 && page.Count != c.Total || int64(len(page.Items)) != min(int64(catalogSize), page.Count-int64(offset)) {
		return false, ErrIncompleteList
	}
	for _, item := range page.Items {
		if _, seen := c.Known[item.ID]; seen || !biliInteger.MatchString(page.Known[item.ID].AID) {
			return false, ErrIncompleteList
		}
	}
	if c.Known == nil {
		c.Known = map[string]Metadata{}
	}
	for id, v := range page.Known {
		c.Known[id] = v
	}
	c.Items = append(c.Items, page.Items...)
	c.Total = page.Count
	return int64(len(c.Items)) == c.Total, nil
}

func AllVideos(ctx context.Context, get Get, mid string, nav map[string]any) (VideoCatalog, error) {
	var c VideoCatalog
	for {
		done, err := c.Next(ctx, get, mid, nav)
		if err != nil {
			return VideoCatalog{}, err
		}
		if done {
			return c, nil
		}
	}
}
