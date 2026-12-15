package comfyui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// PromptRejection retains the small, actionable part of ComfyUI's /prompt
// validation response. The caller can present it to the agent for repair.
type PromptRejection struct {
	Issues []string
}

func (e *PromptRejection) Error() string {
	if len(e.Issues) == 0 {
		return ErrRejected.Error()
	}
	return fmt.Sprintf("%s: %s", ErrRejected, strings.Join(e.Issues, "; "))
}

func (*PromptRejection) Is(target error) bool { return target == ErrRejected }

func parsePromptRejection(body []byte) error {
	var response struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
		Nodes map[string]struct {
			Errors []struct {
				Message string `json:"message"`
				Details string `json:"details"`
			} `json:"errors"`
		} `json:"node_errors"`
	}
	if json.Unmarshal(body, &response) != nil {
		return ErrRejected
	}
	issues := make([]string, 0, 6)
	keys := make([]string, 0, len(response.Nodes))
	for key := range response.Nodes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		for _, item := range response.Nodes[key].Errors {
			if len(issues) == 6 {
				break
			}
			part := strings.TrimSpace(item.Details)
			if part == "" {
				part = strings.TrimSpace(item.Message)
			}
			if at := strings.Index(part, " not in "); at >= 0 {
				part = part[:at]
			}
			part = strings.ReplaceAll(part, "\n", " ")
			if len(part) > 300 {
				part = part[:300]
			}
			issues = append(issues, "node "+key+": "+part)
		}
	}
	if len(issues) == 0 && response.Error.Message != "" {
		issues = append(issues, response.Error.Message)
	}
	return &PromptRejection{Issues: issues}
}
