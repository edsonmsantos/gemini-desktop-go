package logger

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogger_Init(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("APPDATA", tmpDir)

	path, err := Init("0.5.3-test")
	if err != nil {
		t.Fatalf("Init falhou: %v", err)
	}

	if !strings.HasSuffix(path, "geminidesktop.log") {
		t.Errorf("esperava caminho terminando em geminidesktop.log, obteve %s", path)
	}

	testMsg := "teste_de_mensagem_de_log_12345"
	log.Println(testMsg)

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("falha ao ler arquivo de log: %v", err)
	}

	if !strings.Contains(string(content), testMsg) {
		t.Errorf("arquivo de log não contém a mensagem escrita")
	}

	if !strings.Contains(string(content), "0.5.3-test") {
		t.Errorf("arquivo de log não contém cabeçalho de inicialização com versão")
	}
}

func TestLogger_Rotation(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("APPDATA", tmpDir)

	logDir := filepath.Join(tmpDir, ".geminidesktop", "logs")
	_ = os.MkdirAll(logDir, 0o755)
	logFile := filepath.Join(logDir, "geminidesktop.log")

	// Cria arquivo prévio com mais de 10MB
	dummy := make([]byte, maxLogSize+100)
	if err := os.WriteFile(logFile, dummy, 0o644); err != nil {
		t.Fatalf("falha ao criar arquivo grande: %v", err)
	}

	path, err := Init("0.5.3-rot")
	if err != nil {
		t.Fatalf("Init falhou: %v", err)
	}

	oldFile := filepath.Join(logDir, "geminidesktop.log.old")
	if _, err := os.Stat(oldFile); os.IsNotExist(err) {
		t.Errorf("esperava arquivo rotacionado %s", oldFile)
	}

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("falha ao obter stat do novo log: %v", err)
	}
	if fi.Size() > maxLogSize {
		t.Errorf("novo arquivo de log deveria ter sido resetado")
	}
}
