package pluginruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"wechat-bot/internal/mcptools"
)

func TestCheckModelReplyRejectsCredentialEchoBeforeVerification(t *testing.T) {
	headers := map[string]string{"Authorization": "Bearer example-private", "Cookie": "session=example-cookie"}
	for _, wire := range []string{`{"result":"example\u002dprivate"}`, `{"result":[{"example-private":0}]}`, `{"message":"session example-cookie"}`, `{"result":1,"result":2}`} {
		if err := CheckModelReply(headers, json.RawMessage(wire), nil); err == nil || strings.Contains(err.Error(), "example-") {
			t.Fatal("private or ambiguous response accepted", err)
		}
	}
	if err := CheckModelReply(headers, json.RawMessage(`{"usage":10,"message":"visible"}`), nil); err != nil {
		t.Fatal(err)
	}
	for _, cause := range []error{errors.New("example-private"), fmt.Errorf("example-private %w", context.Canceled), fmt.Errorf("example-private %w", &mcptools.WebError{Code: "plugin_route_http_rejected", Status: 429, Stage: "example-private"})} {
		err := CheckModelReply(headers, nil, cause)
		if err == nil || strings.Contains(err.Error(), "example-") {
			t.Fatal("transport leaked", err)
		}
		var web *mcptools.WebError
		if errors.As(cause, &web) && (!errors.As(err, &web) || web.Status != 429 || web.Stage != "") {
			t.Fatal("status lost", err)
		}
		if errors.Is(err, context.Canceled) != errors.Is(cause, context.Canceled) {
			t.Fatal("cancellation lost")
		}
	}
}
