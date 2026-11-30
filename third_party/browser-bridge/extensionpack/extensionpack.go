package extensionpack

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/edsonmsantos/browser-bridge/relay"
)

// EmbeddedFS armazena o sistema de arquivos embutido da extensão.
var EmbeddedFS fs.FS

// SetFS define o fs.FS embutido (populado a partir do pacote raiz).
func SetFS(f fs.FS) {
	EmbeddedFS = f
}

// DefaultExtractDir retorna o diretório padrão de extração (~/.browser-bridge/extension).
func DefaultExtractDir() string {
	return filepath.Join(relay.BaseDir(), "extension")
}

// Extract extrai os arquivos da extensão para o diretório de destino.
func Extract(f fs.FS, targetDir string) (string, error) {
	if targetDir == "" {
		targetDir = DefaultExtractDir()
	}

	sourceFS := f
	if sourceFS == nil {
		sourceFS = EmbeddedFS
	}

	if sourceFS == nil {
		// Fallback: se não estiver embutido no contexto atual, copia de ./extension no disco
		if fi, err := os.Stat("extension"); err == nil && fi.IsDir() {
			if err := copyDir("extension", targetDir); err != nil {
				return "", err
			}
			return targetDir, nil
		}
		return "", fmt.Errorf("sistema de arquivos da extensão não disponível")
	}

	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return "", fmt.Errorf("falha ao criar diretório %s: %w", targetDir, err)
	}

	// Caminha pelos arquivos embutidos
	err := fs.WalkDir(sourceFS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Remove o prefixo "extension/" se presente
		relPath := path
		if strings.HasPrefix(relPath, "extension/") {
			relPath = strings.TrimPrefix(relPath, "extension/")
		} else if relPath == "extension" {
			return nil
		}
		if relPath == "." || relPath == "" {
			return nil
		}

		destPath := filepath.Join(targetDir, relPath)
		if d.IsDir() {
			return os.MkdirAll(destPath, 0755)
		}

		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return err
		}

		srcFile, err := sourceFS.Open(path)
		if err != nil {
			return err
		}
		defer srcFile.Close()

		outFile, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
		if err != nil {
			return err
		}
		defer outFile.Close()

		_, err = io.Copy(outFile, srcFile)
		return err
	})

	if err != nil {
		return "", fmt.Errorf("falha ao extrair extensão: %w", err)
	}

	return targetDir, nil
}

// PrintInstallInstructions imprime os 3 passos de instalação no terminal.
func PrintInstallInstructions(extractedDir string) {
	fmt.Printf(`Extensão extraída com sucesso em: %s

Passos para instalar no Brave / Chrome / Chromium:
1. Abra o navegador e acesse a página: brave://extensions (ou chrome://extensions)
2. Ative o "Modo do desenvolvedor" (Developer mode) no canto superior direito.
3. Clique em "Carregar sem compactação" (Load unpacked) e selecione a pasta:
   %s
`, extractedDir, extractedDir)
}

func copyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			if err := copyFile(srcPath, dstPath); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
