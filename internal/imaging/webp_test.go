package imaging

import (
	"os"
	"path/filepath"
	"testing"
)

// Decodes every sticker the app has downloaded, animated ones included.
func TestDecodeStoredStickers(t *testing.T) {
	base, _ := os.UserConfigDir()
	files, _ := filepath.Glob(filepath.Join(base, "wa-lite", "media", "*", "*.webp"))
	more, _ := filepath.Glob(filepath.Join(base, "wa-lite", "media", "*.webp"))
	files = append(files, more...)
	if len(files) == 0 {
		t.Skip("no stickers on disk")
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		if _, err := DecodeWebP(b); err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
		}
	}
}
