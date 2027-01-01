package linuxnative

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestEventCursorValidationAndMessageIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, page string
		ok         bool
	}{
		{"ordered", `{"items":[{"cursor":"4","kind":"message.committed","data":{"messageId":"msg_one","threadId":"filehelper","direction":"outgoing"}}],"nextCursor":"4"}`, true},
		{"missing data", `{"items":[{"cursor":"4","kind":"message.committed","data":null}],"nextCursor":"4"}`, false},
		{"wrong direction", `{"items":[{"cursor":"4","kind":"message.committed","data":{"messageId":"a","threadId":"b","direction":"incoming","origin":"local_send"}}],"nextCursor":"4"}`, false},
		{"replayed", `{"items":[{"cursor":"3","kind":"message.committed","data":{}}],"nextCursor":"3"}`, false},
		{"wrong tail", `{"items":[{"cursor":"4","kind":"message.committed","data":{}}],"nextCursor":"5"}`, false},
		{"empty", `{"items":[],"nextCursor":"3"}`, true},
		{"empty wrong tail", `{"items":[],"nextCursor":"9"}`, false},
		{"numeric cursor", `{"items":[{"cursor":4,"kind":"message.committed","data":{}}],"nextCursor":"4"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/accounts/test/events" || r.URL.Query().Get("after") != "3" || r.URL.Query().Get("limit") != "100" || r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("event request contract mismatch")
				}
				write(w, tc.page)
			}))
			defer server.Close()
			_, err := testSender(t, server.URL).Events(context.Background(), "3")
			if (err == nil) != tc.ok {
				t.Fatalf("error=%v", err)
			}
		})
	}
	for _, account := range []string{"test", "other"} {
		t.Run(account, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				write(w, `{"id":"msg_one","accountId":"`+account+`","threadId":"filehelper","type":1,"direction":"incoming","body":"text"}`)
			}))
			defer server.Close()
			_, err := testSender(t, server.URL).Message(context.Background(), "msg_one")
			if (err == nil) != (account == "test") {
				t.Fatalf("cross-account result: %v", err)
			}
		})
	}
}

func TestMessagePreservesNativeAndLegacyMentionIDs(t *testing.T) {
	for _, tc := range []struct {
		name, mentions string
		wantIDs        []string
		wantSelf       bool
	}{
		{"native userIds", `{"state":"known","self":true,"userIds":["self","other"]}`, []string{"self", "other"}, true},
		{"legacy ids", `{"state":"known","self":false,"ids":["other"]}`, []string{"other"}, false},
		{"empty ids with native userIds", `{"state":"known","self":true,"ids":[],"userIds":["self"]}`, []string{"self"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				write(w, `{"id":"msg_one","accountId":"test","mentions":`+tc.mentions+`}`)
			}))
			defer server.Close()
			message, err := testSender(t, server.URL).Message(context.Background(), "msg_one")
			if err != nil || message.Mentions.State != "known" || message.Mentions.Self == nil || *message.Mentions.Self != tc.wantSelf || !slices.Equal(message.Mentions.IDs, tc.wantIDs) {
				t.Fatalf("mentions=%+v err=%v", message.Mentions, err)
			}
		})
	}
}

func TestInitialEventCursorRequiresAccountTail(t *testing.T) {
	for _, tc := range []struct {
		payload, cursor string
		ok              bool
	}{
		{`{"id":"test","syncProgress":{"latest":27080}}`, "27080", true},
		{`{"id":"test","syncProgress":{"latest":0}}`, "0", true},
		{`{"id":"test"}`, "", true},
		{`{"id":"other","syncProgress":{"latest":27080}}`, "", false},
		{`{"id":"test","syncProgress":{"latest":-1}}`, "", false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/accounts/test" || r.Method != "GET" {
				t.Error("not a status read")
			}
			write(w, tc.payload)
		}))
		cursor, available, err := testSender(t, server.URL).InitialEventCursor(t.Context())
		server.Close()
		if (err == nil) != tc.ok || available != (tc.cursor != "") || cursor != tc.cursor {
			t.Fatal(tc, cursor, available, err)
		}
	}
}
