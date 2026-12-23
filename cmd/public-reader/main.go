// ReadPublic handles one anonymous GET for a standalone parser. Hosted tools
// continue to use their host's authorization and transport.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"time"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/webresearch"
)

type request struct {
	Gallery   *webresearch.Gallery `json:"gallery"`
	Research  *webresearch.Request `json:"research"`
	Reference []byte               `json:"reference"`
	Kind      string               `json:"kind"`
	URL       string               `json:"url"`
	MaxBytes  int64                `json:"max_bytes"`
	Seconds   int64                `json:"timeout_seconds"`
}

func failure(code string) map[string]any {
	return map[string]any{"ok": false, "error": code}
}

func handle(in io.Reader) map[string]any {
	var req request
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		return failure("invalid_request")
	}
	if req.Kind == "research" && req.Research != nil {
		if req.Research.SourceMessageID != "" || len(req.Reference) > 8<<20 || len(req.Reference) > 0 && req.Research.Reference != "" {
			return failure("invalid_reference")
		}
		if req.Gallery != nil && len(req.Gallery.Rows) > 256 {
			return failure("invalid_gallery")
		}
		result := (webresearch.Engine{Gallery: req.Gallery, ReferenceBytes: req.Reference}).Run(context.Background(), *req.Research)
		data, _ := json.Marshal(result)
		var out map[string]any
		if json.Unmarshal(data, &out) != nil {
			return failure("invalid_research_result")
		}
		if req.Gallery != nil && result.OK {
			out["_gallery"] = req.Gallery
		}
		return out
	}
	read := mcptools.ReadPublicPluginPage
	switch req.Kind {
	case "page":
	case "share":
		read = mcptools.ReadPublicPluginShareSource
	default:
		return failure("invalid_request")
	}
	if req.MaxBytes <= 0 || req.MaxBytes > 4<<20 {
		return failure("page_transport_limit_exceeded")
	}
	if req.Seconds <= 0 || req.Seconds > int64((1<<63-1)/time.Second) {
		return failure("invalid_timeout_seconds")
	}
	timeout := time.Duration(req.Seconds) * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	body, ct, final, err := read(ctx, req.URL, req.MaxBytes, timeout)
	if err != nil {
		var web *mcptools.WebError
		if errors.As(err, &web) && web.Code != "" {
			return failure(web.Code)
		}
		return failure("public_read_failed")
	}
	if body == nil {
		body = []byte{}
	}
	return map[string]any{"ok": true, "url": final, "content_type": ct, "body_base64": body}
}

func main() {
	if len(os.Args) == 4 && os.Args[1] == "--owner-session" {
		seconds, _ := strconv.Atoi(os.Args[3])
		if json.NewEncoder(os.Stdout).Encode(webresearch.OwnerSession(os.Args[2], seconds)) != nil {
			os.Exit(1)
		}
		return
	}
	if err := json.NewEncoder(os.Stdout).Encode(handle(os.Stdin)); err != nil {
		os.Exit(1)
	}
}
