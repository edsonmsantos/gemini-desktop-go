package extensionpack_test

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/edsonmsantos/browser-bridge/extensionpack"
)

func TestExtensionPack_Extract(t *testing.T) {
	fakeFS := fstest.MapFS{
		"extension/manifest.json": {
			Data: []byte(`{"name": "browser-bridge"}`),
		},
		"extension/background.js": {
			Data: []byte(`console.log("bg");`),
		},
	}

	targetDir := t.TempDir()
	outDir, err := extensionpack.Extract(fakeFS, targetDir)
	if err != nil {
		t.Fatalf("Extract falhou: %v", err)
	}
	if outDir != targetDir {
		t.Fatalf("outDir inesperado: %s", outDir)
	}

	manifestBytes, err := os.ReadFile(filepath.Join(targetDir, "manifest.json"))
	if err != nil || !stringsContains(string(manifestBytes), "browser-bridge") {
		t.Fatalf("manifest.json incorreto: %v", err)
	}

	bgBytes, err := os.ReadFile(filepath.Join(targetDir, "background.js"))
	if err != nil || !stringsContains(string(bgBytes), "console.log") {
		t.Fatalf("background.js incorreto: %v", err)
	}
}

func stringsContains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || (len(s) > 0 && len(sub) > 0 && (s[:len(sub)] == sub || stringsContains(s[1:], sub))))
}
