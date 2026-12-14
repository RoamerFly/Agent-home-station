// ExternalHost processes one owner-requested phase. Only this process reads
// connections and credentials. The packaged parser receives projected data.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/plugins"
	"wechat-bot/internal/strictjson"
)

type registration struct {
	Connections []plugins.Installed     `json:"connections"`
	Servers     []mcptools.ServerConfig `json:"mcp_servers"`
}
type request struct {
	Config    string            `json:"config"`
	Phase     string            `json:"phase"`
	Tool      string            `json:"tool"`
	Server    string            `json:"server"`
	Cursor    string            `json:"cursor"`
	Arguments json.RawMessage   `json:"arguments"`
	Ticket    plugins.JobTicket `json:"ticket"`
	Revision  string            `json:"revision"`
}

type result = map[string]any

func fail(code string) result { return result{"error": code} }

func process(ctx context.Context, r request) result {
	data, err := os.ReadFile(r.Config)
	if err != nil {
		return fail("configuration_unavailable")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	var cfg registration
	if _, err := strictjson.Decode(data); err != nil || strictjson.DecodeKnownFields(data, &cfg) != nil || cfg.Connections == nil && cfg.Servers == nil {
		return fail("configuration_invalid")
	}
	if r.Phase == "mcp-list" || r.Phase == "mcp-call" {
		return mcpRequest(ctx, cfg.Servers, r)
	}
	bridge, err := plugins.NewExternalBridge(cfg.Connections)
	if err != nil {
		return fail("configuration_invalid")
	}
	sync := bridge.Protocol().Tools
	if r.Phase == "list" {
		var names, jobs, servers []string
		for _, tool := range sync {
			names = append(names, tool.Name)
		}
		for _, tool := range bridge.TaskTools() {
			if tool.Job != nil {
				jobs = append(jobs, tool.Name)
			}
		}
		for _, server := range cfg.Servers {
			if server.Enabled && server.Normalized().Transport == "http" {
				servers = append(servers, server.ID)
			}
		}
		return result{"calls": names, "jobs": jobs, "mcp_servers": servers}
	}
	in := plugins.ExternalRequest{Phase: r.Phase, Tool: r.Tool, Arguments: r.Arguments}
	out := result{}
	switch r.Phase {
	case "call":
		i := slices.IndexFunc(sync, func(t plugins.ExternalProtocolTool) bool { return t.Name == r.Tool })
		if i < 0 {
			return fail("external_tool_unavailable")
		}
		out["protocol"] = plugins.ExternalProtocol{Version: 1, Tools: sync[i : i+1]}
	case "start", "poll", "cancel":
		policy, err := bridge.Task(r.Tool)
		if err != nil || policy.Protocol.Tool.Job == nil {
			return fail("external_job_unavailable")
		}
		if r.Phase == "cancel" && !policy.CanCancel {
			return fail("cancel_unavailable")
		}
		revision := fmt.Sprintf("%x", sha256.Sum256(data))
		tool := policy.Protocol.Tool
		if r.Phase == "start" {
			in.Ticket = plugins.JobTicket{Tool: r.Tool, Fingerprint: tool.Fingerprint, State: "submitting"}
		} else {
			if revision != r.Revision || r.Ticket.Tool != r.Tool || r.Ticket.State != "waiting" || r.Ticket.Fingerprint != tool.Fingerprint || !plugins.ValidExternalRemoteID(r.Ticket.RemoteID) {
				return fail("ticket_or_configuration_changed")
			}
			in.Ticket = r.Ticket
		}
		out["ticket"] = in.Ticket
		out["revision"] = revision
		out["protocol"] = policy.Protocol
		out["can_cancel"] = policy.CanCancel
	default:
		return fail("invalid_operation")
	}
	reply, err := bridge.Execute(ctx, in)
	if err != nil {
		return fail("external_request_unconfirmed")
	}
	out["reply"] = reply
	return out
}

func mcpRequest(ctx context.Context, servers []mcptools.ServerConfig, r request) result {
	i := slices.IndexFunc(servers, func(c mcptools.ServerConfig) bool { return c.ID == r.Server && c.Enabled })
	if i < 0 {
		return fail("mcp_unavailable")
	}
	server := servers[i].Normalized()
	if server.Transport != "http" {
		return fail("mcp_http_required")
	}
	hub, err := mcptools.New([]mcptools.ServerConfig{server})
	if err != nil {
		return fail("configuration_invalid")
	}
	defer hub.Close()
	method := "tools/list"
	params := result{}
	if r.Phase == "mcp-call" {
		method = "tools/call"
		params["name"] = r.Tool
		params["arguments"] = r.Arguments
	} else if r.Cursor != "" {
		params["cursor"] = r.Cursor
	}
	body, err := json.Marshal(params)
	if err != nil {
		return fail("invalid_arguments")
	}
	raw, err := hub.Request(ctx, server.ID, method, body)
	if err != nil || mcptools.CheckStoredMCPResult(server, raw) != nil {
		return fail("external_request_unconfirmed")
	}
	return result{"raw_result": raw, "allowlist": server.Tools}
}

func main() {
	var r request
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	out := fail("invalid_request")
	if dec.Decode(&r) == nil && dec.Decode(new(any)) == io.EOF {
		out = process(context.Background(), r)
	}
	if json.NewEncoder(os.Stdout).Encode(out) != nil {
		os.Exit(1)
	}
}
