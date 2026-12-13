//go:build linux

package win32

import (
	"slices"
	"testing"
)

func TestFilePaths(t *testing.T) {
	got := filePaths([]string{"file:///tmp/a%20%C3%A7.png\r", "https://x.y/z.png", "", "file:///b"})
	if !slices.Equal(got, []string{"/tmp/a ç.png", "/b"}) {
		t.Errorf("%q", got)
	}
}

func TestExecQuote(t *testing.T) {
	if got := execQuote(`/a b/$c%`); got != `"/a b/\\$c%%"` {
		t.Error(got)
	}
}

func TestAutostartChoice(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	SetAutostart(false)
	if AutostartEnabled() {
		t.Error("still on")
	}
}
