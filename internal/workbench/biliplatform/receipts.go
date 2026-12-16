package biliplatform

import (
	"errors"
	"net/http"
	"net/url"
)

// An endpoint may omit its echoes, but every supplied ID must agree, including
// numeric and string representations of the same field. Never round through float64.
func matches(row map[string]any, field, want string) bool {
	for _, key := range []string{field, field + "_str"} {
		if v, ok := row[key]; ok && (want == "" || biliString(v) != want) {
			return false
		}
	}
	return true
}

func verifyReceipt(path string, form url.Values, mid string, data map[string]any) (string, error) {
	var fields []string
	switch path {
	case ReplyAdd:
		reply := biliMap(data["reply"])
		if data["reply"] != nil && reply == nil {
			return "", ErrUnverified
		}
		rid := ID(reply, "rpid")
		if rid == "" {
			rid = ID(data, "rpid")
		}
		if !biliInteger.MatchString(rid) || rid == form.Get("root") || rid == form.Get("parent") {
			return "", ErrUnverified
		}
		for _, row := range []map[string]any{data, reply} {
			if !matches(row, "rpid", rid) || !matches(row, "mid", mid) || !matches(biliMap(row["member"]), "mid", mid) {
				return "", ErrUnverified
			}
			for _, key := range []string{"root", "parent", "oid", "type"} {
				if !matches(row, key, form.Get(key)) {
					return "", ErrUnverified
				}
			}
		}
		return rid, nil
	case ReplyAction:
		fields = []string{"oid", "type", "rpid", "action"}
	case ReplyDelete:
		fields = []string{"oid", "type", "rpid", "fid"}
	case CleanupBlockPath:
		fields = []string{"oid", "rpid", "fid", "act"}
	case DanmakuLike:
		fields = []string{"oid", "dmid", "op"}
	default:
		return "", ErrUnverified
	}
	for _, key := range fields {
		if !matches(data, key, form.Get(key)) {
			return "", ErrUnverified
		}
	}
	return "", nil
}

// Submit performs one already-authorized request. Hosts decide how to journal
// the result and must keep an uncertain write pending when verification fails.
func Submit(client *http.Client, req *http.Request, form url.Values, mid string) (map[string]any, string, error) {
	raw, err := Raw(client, req)
	if err != nil {
		return nil, "", err
	}
	data, err := Decode(raw)
	var response *ResponseError
	if err != nil && !(req.URL.Path == DanmakuLike && errors.As(err, &response) && response.Code == 65006) {
		return nil, "", err
	}
	rid, check := verifyReceipt(req.URL.Path, form, mid, data)
	if check != nil {
		return nil, "", check
	}
	return data, rid, err
}
