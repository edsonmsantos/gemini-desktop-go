package updatehost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edsonmsantos/browser-bridge/crxsign"
	"github.com/edsonmsantos/browser-bridge/extensionpack"
)

func TestUpdateHostBundle(t *testing.T) {
	// Wiring do FS: aponta para a pasta real da extensão (mesmo padrão do main.go via init).
	extensionpack.SetFS(os.DirFS("../extension"))

	tempDir := t.TempDir()
	baseURL := "https://my-vps.example.com/browser-bridge"

	err := RunUpdateHostBundle(baseURL, tempDir)
	if err != nil {
		t.Fatalf("RunUpdateHostBundle falhou: %v", err)
	}

	crxPath := filepath.Join(tempDir, "ext.crx")
	xmlPath := filepath.Join(tempDir, "update.xml")

	crxData, err := os.ReadFile(crxPath)
	if err != nil {
		t.Fatalf("falha ao ler ext.crx gerado: %v", err)
	}
	if len(crxData) < 16 || string(crxData[:4]) != "Cr24" {
		t.Fatalf("ext.crx gerado é inválido (tamanho=%d)", len(crxData))
	}

	xmlData, err := os.ReadFile(xmlPath)
	if err != nil {
		t.Fatalf("falha ao ler update.xml gerado: %v", err)
	}
	xmlStr := string(xmlData)
	if !strings.Contains(xmlStr, crxsign.ExtensionID()) {
		t.Errorf("update.xml não contém o ID fixo: %s", xmlStr)
	}
	if !strings.Contains(xmlStr, "https://my-vps.example.com/browser-bridge/ext.crx") {
		t.Errorf("update.xml não contém a URL base correta: %s", xmlStr)
	}
	// A versão no update.xml deve refletir o manifest da extensão (não hardcode).
	manifestData, err := os.ReadFile(filepath.Join("..", "extension", "manifest.json"))
	if err != nil {
		t.Fatalf("falha ao ler manifest real: %v", err)
	}
	manifestVersion := strings.TrimSpace(strings.Split(string(manifestData), "\"version\": \"")[1])
	manifestVersion = manifestVersion[:strings.Index(manifestVersion, "\"")]
	if !strings.Contains(xmlStr, "version=\""+manifestVersion+"\"") {
		t.Errorf("update.xml com versão %q, esperado %q (do manifest)", versionFromXML(xmlStr), manifestVersion)
	}
}

func versionFromXML(xmlStr string) string {
	const key = "version=\""
	i := strings.Index(xmlStr, key)
	if i < 0 {
		return "(sem versão)"
	}
	rest := xmlStr[i+len(key):]
	if j := strings.Index(rest, "\""); j >= 0 {
		return rest[:j]
	}
	return "(sem fechamento)"
}
