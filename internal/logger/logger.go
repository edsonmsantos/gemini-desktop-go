package logger

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

var (
	mu          sync.Mutex
	logFile     *os.File
	currentPath string
	currentDir  string
)

const maxLogSize = 10 * 1024 * 1024 // 10 MB

// tolerantWriter ignora erros de escrita. Em apps GUI do Windows o handle de
// stderr é inválido; sem isso, um io.MultiWriter abortaria o log inteiro no
// primeiro erro e nada chegaria ao arquivo.
type tolerantWriter struct{ w io.Writer }

func (t tolerantWriter) Write(p []byte) (int, error) {
	_, _ = t.w.Write(p)
	return len(p), nil
}

// Init inicializa o sistema de logs gravando simultaneamente em stderr e em arquivo.
// O arquivo de log é criado preferencialmente na pasta de dados (~/.geminidesktop/logs/geminidesktop.log)
// e, se a pasta do executável for gravável, também espelhado ou gravado na pasta do .exe.
func Init(appVersion string) (string, error) {
	mu.Lock()
	defer mu.Unlock()

	dir := resolveLogDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("falha ao criar pasta de logs %s: %w", dir, err)
	}

	mainLogPath := filepath.Join(dir, "geminidesktop.log")

	// Rotação simples: se o arquivo ultrapassar 10MB, rotaciona para .old
	if fi, err := os.Stat(mainLogPath); err == nil && fi.Size() > maxLogSize {
		oldPath := filepath.Join(dir, "geminidesktop.log.old")
		_ = os.Remove(oldPath)
		_ = os.Rename(mainLogPath, oldPath)
	}

	f, err := os.OpenFile(mainLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return "", fmt.Errorf("falha ao abrir arquivo de log %s: %w", mainLogPath, err)
	}

	writers := []io.Writer{tolerantWriter{f}, tolerantWriter{os.Stderr}}

	// Tenta criar também na pasta do executável caso seja diferente e gravável
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		if realExe, err := filepath.EvalSymlinks(exe); err == nil {
			exeDir = filepath.Dir(realExe)
		}
		if exeDir != dir {
			exeLogPath := filepath.Join(exeDir, "geminidesktop.log")
			if exeF, err := os.OpenFile(exeLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
				writers = append(writers, tolerantWriter{exeF})
			}
		}
	}

	multi := io.MultiWriter(writers...)
	log.SetOutput(multi)
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)

	logFile = f
	currentPath = mainLogPath
	currentDir = dir

	exePath, _ := os.Executable()
	log.Println("================================================================================")
	log.Printf("Gemini Desktop inicializado | Versão: %s | SO: %s/%s | PID: %d", appVersion, runtime.GOOS, runtime.GOARCH, os.Getpid())
	log.Printf("Executável: %s", exePath)
	log.Printf("Arquivo de Log principal: %s", mainLogPath)
	log.Println("================================================================================")

	return mainLogPath, nil
}

// GetLogPath retorna o caminho do arquivo de log principal ativo.
func GetLogPath() string {
	mu.Lock()
	defer mu.Unlock()
	return currentPath
}

// GetLogDir retorna a pasta onde os logs são armazenados.
func GetLogDir() string {
	mu.Lock()
	defer mu.Unlock()
	if currentDir != "" {
		return currentDir
	}
	return resolveLogDir()
}

func resolveLogDir() string {
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "geminidesktop", "logs")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "geminidesktop", "logs")
	}
	return filepath.Join(home, ".geminidesktop", "logs")
}
