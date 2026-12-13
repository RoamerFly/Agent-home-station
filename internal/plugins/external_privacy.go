package plugins

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"

	"wechat-bot/internal/strictjson"
)

// An HTTP operation may have taken effect when the provider echoes a credential.
// Return no raw diagnostic or substitute ticket. The host keeps its normal
// unknown-outcome record and must not submit the operation again.
var errExternalPrivate = errors.New("external_response_contains_protected_data")

type externalSecrets []string

func (b *ExternalBridge) protectedValues(name string) (externalSecrets, error) {
	if _, ok := b.runtime.tools[name]; !ok {
		return nil, errExternalPrivate
	}
	id, _, ok := strings.Cut(name, "__")
	item, exists := b.runtime.installed[id]
	if !ok || !exists || !item.Enabled {
		return nil, errExternalPrivate
	}
	var values externalSecrets
	for _, v := range item.Secrets {
		if v == "" {
			continue
		}
		values = append(values, v, url.QueryEscape(v), url.PathEscape(v))
	}
	slices.SortFunc(values, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return slices.Compact(values), nil
}

func (secrets externalSecrets) contains(v string) bool {
	for _, s := range secrets {
		if strings.Contains(v, s) {
			return true
		}
	}
	return false
}

// Inspect decoded JSON strings as well as literal bytes. The byte pass also
// covers non-JSON downloads. Do not impose a new nesting limit on clean data.
func (secrets externalSecrets) reflected(data []byte) bool {
	if len(secrets) == 0 {
		return false
	}
	for _, s := range secrets {
		if bytes.Contains(data, []byte(s)) {
			return true
		}
	}
	if !bytes.ContainsRune(data, '\\') || !json.Valid(data) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	for d.InputOffset() < int64(len(data)) {
		tok, err := d.Token()
		if err != nil {
			break
		}
		if v, ok := tok.(string); ok && secrets.contains(v) {
			return true
		}
	}
	return false
}

// CheckStoredResponse checks a previously saved body before replay, paging,
// media staging or a follow-up request. Signed evidence is never rewritten.
func (b *ExternalBridge) CheckStoredResponse(name string, data []byte, contentType string) error {
	secrets, err := b.protectedValues(name)
	if err != nil || secrets.contains(contentType) || secrets.reflected(data) {
		return errExternalPrivate
	}
	return nil
}

// Only a declared display string may be masked. Identifiers, state, polling
// seeds, media URLs, binary data and ambiguous replies must remain exact.
func (b *ExternalBridge) checkedReply(name, phase string, data []byte, typ string) (ExternalResponse, error) {
	secrets, err := b.protectedValues(name)
	if err != nil || secrets.contains(typ) {
		return ExternalResponse{}, errExternalPrivate
	}
	if !secrets.reflected(data) {
		return externalReply(data, typ), nil
	}
	tool := b.runtime.tools[name]
	path := tool.TextPath
	media := tool.MediaURLPath
	if tool.Poll != nil {
		if tool.Poll.TextPath != "" {
			path = tool.Poll.TextPath
		}
		if tool.Poll.MediaURLPath != "" {
			media = tool.Poll.MediaURLPath
		}
		if path == tool.Poll.StatusPath || (tool.Job != nil && path == tool.Job.IDPath) || (tool.Job == nil && phase == "start") {
			return ExternalResponse{}, errExternalPrivate
		}
	}
	if phase == "cancel" || path == "" || path == media || !isJSON(typ, data) {
		return ExternalResponse{}, errExternalPrivate
	}
	value, err := strictjson.Decode(data)
	if err != nil {
		return ExternalResponse{}, errExternalPrivate
	}
	parent, field := value, path
	if dot := strings.LastIndexByte(path, '.'); dot >= 0 {
		parent = ExternalHTTPValue(value, path[:dot])
		field = path[dot+1:]
	}
	obj, ok := parent.(map[string]any)
	if !ok {
		return ExternalResponse{}, errExternalPrivate
	}
	text, ok := obj[field].(string)
	if !ok || !secrets.contains(text) {
		return ExternalResponse{}, errExternalPrivate
	}
	for _, s := range secrets {
		text = strings.ReplaceAll(text, s, "[已隐藏]")
	}
	obj[field] = text
	safe, err := json.Marshal(value)
	if err != nil || len(safe) > maxJSON || secrets.reflected(safe) {
		return ExternalResponse{}, errExternalPrivate
	}
	return externalReply(safe, typ), nil
}

// CheckStoredTicket also covers completed legacy jobs whose output is returned
// directly from their saved ticket without loading the original reply again.
func (b *ExternalBridge) CheckStoredTicket(ticket JobTicket) error {
	data, err := json.Marshal(ticket)
	if err != nil || b.CheckStoredResponse(ticket.Tool, data, "") != nil {
		return errExternalPrivate
	}
	for _, media := range ticket.Output.Media {
		if b.CheckStoredResponse(ticket.Tool, media.Data, media.MIMEType) != nil {
			return errExternalPrivate
		}
		if media.Base64Data != "" {
			decoded, err := base64.StdEncoding.Strict().DecodeString(media.Base64Data)
			if err != nil || b.CheckStoredResponse(ticket.Tool, decoded, media.MIMEType) != nil {
				return errExternalPrivate
			}
		}
	}
	return nil
}
