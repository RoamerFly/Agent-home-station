package biliplatform

import "context"

// Browse keeps online pagination, closed areas and local receipt fallback
// independent of the desktop session and its private cache.
type Browse struct {
	OID, Type, Kind, Action, Root, Sort string
	Page, PageSize                      int
	Get                                 Get
	Record                              func(map[string]any) error
	Recent                              func() []map[string]any
	Paused                              func(error) bool
	Media                               func(map[string]any)
}

func (in Browse) Read(ctx context.Context) (any, error) {
	path, q, page, err := CommentPage(in.OID, in.Type, in.Action, in.Root, in.Sort, in.Page, in.PageSize)
	if err != nil {
		return nil, err
	}

	data, err := in.Get(ctx, path, q)
	if CommentsClosed(err) {
		return map[string]any{"comments_closed": true}, nil
	}
	if err == nil && in.Action == "comments" && in.Kind == "video" {
		err = in.Record(data)
	}
	if in.Action == "thread" && in.Kind == "video" && page == 1 {
		rows, _ := data["replies"].([]any)
		emptyThread := err == nil && len(rows) == 0 && ValidRoot(biliMap(data["root"]), in.OID, in.Type, in.Root)

		if emptyThread || err != nil && in.Paused(err) {
			if local := in.Recent(); len(local) > 0 {
				if data == nil {
					data = map[string]any{}
				}
				data["local_replies"] = local
				if err != nil {
					data["thread_warning"] = err.Error()
					err = nil
				}
			}
		}
	}
	rows, _ := data["replies"].([]any)
	for _, raw := range rows {
		in.Media(biliMap(raw))
	}
	return Wire(data), err
}
