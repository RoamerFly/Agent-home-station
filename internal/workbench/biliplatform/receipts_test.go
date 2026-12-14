package biliplatform

import (
	"errors"
	"net/url"
	"testing"
)

func TestReplyEvidence(t *testing.T) {
	q := url.Values{"root": {"101"}, "parent": {"102"}, "oid": {"42"}, "type": {"1"}}
	for _, bad := range []string{`{}`, `{"rpid":101}`, `{"rpid":102}`, `{"rpid":888,"rpid_str":"999"}`, `{"rpid":888,"reply":{"rpid":777}}`, `{"rpid":888,"parent":101}`, `{"rpid":888,"reply":{"member":{"mid":98}}}`, `{"rpid":888,"reply":{"oid":22}}`} {
		row, e := Decode([]byte(`{"code":0,"data":` + bad + `}`))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = verifyReceipt(ReplyAdd, q, "99", row); !errors.Is(e, ErrUnverified) {
			t.Fatal(bad, e)
		}
	}
	row, e := Decode([]byte(`{"code":0,"data":{"reply":{"rpid":9007199254740995,"rpid_str":"9007199254740995","parent":102,"root":101,"oid":42,"mid":99}}}`))
	if e != nil {
		t.Fatal(e)
	}
	if rid, e := verifyReceipt(ReplyAdd, q, "99", row); e != nil || rid != "9007199254740995" {
		t.Fatal(rid, e)
	}
	for _, bad := range []string{`{"code":0}{}`, `{"code":0,`, `{"data":{}}`} {
		if _, e := Decode([]byte(bad)); !errors.Is(e, ErrIncomplete) {
			t.Fatal(bad, e)
		}
	}
}
