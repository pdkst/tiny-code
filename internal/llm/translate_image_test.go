package llm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToAnthropicMessagesIncludesImageBlock(t *testing.T) {
	msgs := []Message{{
		Role: "user",
		Content: []ContentBlock{
			{Type: "text", Text: "describe"},
			{Type: "image", MediaType: "image/png", Data: "QUJD"},
		},
	}}
	wire := toAnthropicMessages(msgs)
	if len(wire) != 1 || len(wire[0].Content) != 2 {
		t.Fatalf("wire = %+v", wire)
	}
	img := wire[0].Content[1]
	if img.Type != "image" || img.Source == nil || img.Source.Type != "base64" || img.Source.MediaType != "image/png" || img.Source.Data != "QUJD" {
		t.Fatalf("image block = %+v source=%+v", img, img.Source)
	}
	body, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"type":"image"`) || !strings.Contains(string(body), `"media_type":"image/png"`) {
		t.Fatalf("marshaled wire missing image: %s", body)
	}
}

func TestToOpenAIMessagesIncludesImageParts(t *testing.T) {
	msgs := []Message{{
		Role: "user",
		Content: []ContentBlock{
			{Type: "text", Text: "describe"},
			{Type: "image", MediaType: "image/jpeg", Data: "QUJD"},
		},
	}}
	wire := toOpenAIMessages(msgs)
	if len(wire) != 1 {
		t.Fatalf("wire = %+v", wire)
	}
	parts, ok := wire[0].Content.([]openAIContentPart)
	if !ok || len(parts) != 2 {
		t.Fatalf("content = %#v, want two parts", wire[0].Content)
	}
	if parts[0].Type != "text" || parts[0].Text != "describe" {
		t.Fatalf("text part = %+v", parts[0])
	}
	if parts[1].Type != "image_url" || parts[1].ImageURL == nil || parts[1].ImageURL.URL != "data:image/jpeg;base64,QUJD" {
		t.Fatalf("image part = %+v", parts[1])
	}
	body, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"type":"image_url"`) || !strings.Contains(string(body), "data:image/jpeg;base64,QUJD") {
		t.Fatalf("marshaled wire missing image part: %s", body)
	}

	// Plain text messages keep the simple string content form.
	plain := toOpenAIMessages([]Message{TextMessage("user", "hi")})
	if _, ok := plain[0].Content.(string); !ok {
		t.Fatalf("plain content = %#v, want string", plain[0].Content)
	}
}
