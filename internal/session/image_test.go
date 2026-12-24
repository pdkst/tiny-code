package session

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLinesToMessagesHydratesImageData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(path, []byte("png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines := []Line{{
		Type:      "user",
		Content:   "看图",
		Images:    []ImageAttachment{{Name: "Image #1", MediaType: "image/png", Path: path}},
		Timestamp: time.Now(),
	}}
	msgs := LinesToMessages(lines)
	if len(msgs) != 1 || len(msgs[0].Images) != 1 {
		t.Fatalf("messages = %+v", msgs)
	}
	img := msgs[0].Images[0]
	if img.Data != base64.StdEncoding.EncodeToString([]byte("png-bytes")) {
		t.Fatalf("image data = %q, want hydrated base64", img.Data)
	}
	// Export includes the attachment name.
	md := ExportMarkdown(lines)
	if !containsString(md, "附图: Image #1") {
		t.Fatalf("export missing image note:\n%s", md)
	}
}

func containsString(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
