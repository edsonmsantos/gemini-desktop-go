package updatehost

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/edsonmsantos/browser-bridge/crxsign"
	"github.com/edsonmsantos/browser-bridge/extensionpack"
)

// manifestVersion lê o campo "version" do manifest da extensão embutida,
// garantindo que o update.xml nunca fique defasado em relação ao CRX.
// Tenta os dois layouts de FS: embed ("extension/manifest.json") e DirFS
// apontado direto para a pasta da extensão ("manifest.json", usado em testes).
func manifestVersion() string {
	if extensionpack.EmbeddedFS == nil {
		return "0.0.0"
	}
	for _, path := range []string{"extension/manifest.json", "manifest.json"} {
		data, err := fs.ReadFile(extensionpack.EmbeddedFS, path)
		if err != nil {
			continue
		}
		var m struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &m) == nil && m.Version != "" {
			return m.Version
		}
	}
	return "0.0.0"
}

// RunUpdateHostBundle empacota o CRX3 e gera o manifesto update.xml para hospedagem externa em VPS.
func RunUpdateHostBundle(baseURL, outDir string) error {
	if strings.TrimSpace(baseURL) == "" {
		return errors.New("a flag --base-url <url> é obrigatória (ex.: https://meu-dominio.com/browser-bridge)")
	}
	if outDir == "" {
		outDir = "."
	}

	if err := os.MkdirAll(outDir, 0755); err != nil {
		return fmt.Errorf("falha ao criar diretório de saída %s: %w", outDir, err)
	}

	privKey, err := crxsign.DefaultPrivateKey()
	if err != nil {
		return fmt.Errorf("falha ao obter chave privada padrão: %w", err)
	}

	files := make(map[string][]byte)

	sourceFS := extensionpack.EmbeddedFS
	if sourceFS != nil {
		_ = fs.WalkDir(sourceFS, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			relPath := path
			if strings.HasPrefix(relPath, "extension/") {
				relPath = strings.TrimPrefix(relPath, "extension/")
			} else if relPath == "extension" || relPath == "." {
				return nil
			}
			data, readErr := fs.ReadFile(sourceFS, path)
			if readErr != nil {
				return readErr
			}
			files[relPath] = data
			return nil
		})
	}

	if len(files) == 0 {
		extDirs := []string{"extension", "../extension", "../../extension"}
		for _, dir := range extDirs {
			if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
				_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
					if err != nil || info.IsDir() {
						return err
					}
					rel, relErr := filepath.Rel(dir, path)
					if relErr != nil {
						return relErr
					}
					data, readErr := os.ReadFile(path)
					if readErr != nil {
						return readErr
					}
					files[filepath.ToSlash(rel)] = data
					return nil
				})
				if len(files) > 0 {
					break
				}
			}
		}
	}

	if len(files) == 0 {
		return errors.New("nenhum arquivo da extensão encontrado para empacotar")
	}

	crxBytes, err := crxsign.PackCRX(files, privKey)
	if err != nil {
		return fmt.Errorf("falha ao empacotar CRX3: %w", err)
	}

	crxPath := filepath.Join(outDir, "ext.crx")
	if err := os.WriteFile(crxPath, crxBytes, 0644); err != nil {
		return fmt.Errorf("falha ao gravar %s: %w", crxPath, err)
	}

	updateXML := crxsign.GenerateUpdateXML(crxsign.ExtensionID(), baseURL, manifestVersion())
	xmlPath := filepath.Join(outDir, "update.xml")
	if err := os.WriteFile(xmlPath, []byte(updateXML), 0644); err != nil {
		return fmt.Errorf("falha ao gravar %s: %w", xmlPath, err)
	}

	return nil
}
