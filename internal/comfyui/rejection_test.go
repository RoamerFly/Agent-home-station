package comfyui

import (
	"errors"
	"strings"
	"testing"
)

func TestPromptRejectionIdentifiesInvalidModelWithoutDumpingChoices(t *testing.T) {
	body := []byte(`{"error":{"type":"prompt_outputs_failed_validation","message":"Prompt outputs failed validation"},"node_errors":{"1":{"errors":[{"message":"Value not in list","details":"unet_name: 'old-model.safetensors' not in ['new-model.safetensors', 'other.safetensors']"}]}}}`)
	err := parsePromptRejection(body)
	if !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), "node 1: unet_name: 'old-model.safetensors'") || strings.Contains(err.Error(), "other.safetensors") {
		t.Fatalf("rejection detail: %v", err)
	}
}
