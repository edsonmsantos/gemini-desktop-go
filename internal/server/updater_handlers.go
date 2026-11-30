package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"

	"geminidesktop-go/internal/logger"
	"geminidesktop-go/internal/updater"
)

// SetCheckUpdateFunc injeta a função disparadora de verificação manual de atualização
func (s *Server) SetCheckUpdateFunc(fn func() (*updater.UpdateInfo, error)) {
	s.updaterMu.Lock()
	defer s.updaterMu.Unlock()
	s.checkUpdateFn = fn
}

// SetUpdaterStatus define o estado atual do subsistema de atualização
func (s *Server) SetUpdaterStatus(status string, info *updater.UpdateInfo, errMsg string) {
	s.updaterMu.Lock()
	s.updaterStatus = status
	if info != nil {
		s.updaterInfo = info
	}
	s.updaterError = errMsg
	s.updaterMu.Unlock()
}

// GetUpdaterStatus retorna o status atual, info e eventual mensagem de erro
func (s *Server) GetUpdaterStatus() (string, *updater.UpdateInfo, string) {
	s.updaterMu.RLock()
	defer s.updaterMu.RUnlock()
	status := s.updaterStatus
	if status == "" {
		status = "idle"
	}
	return status, s.updaterInfo, s.updaterError
}

// BroadcastUpdateStatus envia notificação de status de atualização via WebSocket
func (s *Server) BroadcastUpdateStatus(status string, info *updater.UpdateInfo, errMsg string) {
	s.SetUpdaterStatus(status, info, errMsg)
	payload := map[string]interface{}{
		"type":   "update_status",
		"status": status,
		"error":  errMsg,
	}
	if info != nil {
		payload["update"] = map[string]interface{}{
			"version":    info.Version,
			"url":        info.URL,
			"sha256":     info.SHA256,
			"size":       info.Size,
			"notes":      info.Notes,
			"releasedAt": info.ReleasedAt,
		}
	}
	s.broadcastJSON(payload)
}

// GET /api/updater/status — retorna o status de atualização atual
func (s *Server) handleUpdaterStatus(w http.ResponseWriter, r *http.Request) {
	status, info, errMsg := s.GetUpdaterStatus()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"currentVersion": updater.AppVersion,
		"status":         status,
		"update":         info,
		"error":          errMsg,
	})
}

// POST /api/updater/check — dispara verificação de atualização sob demanda
func (s *Server) handleUpdaterCheck(w http.ResponseWriter, r *http.Request) {
	s.updaterMu.RLock()
	fn := s.checkUpdateFn
	s.updaterMu.RUnlock()

	if fn == nil {
		// Retorna o status atual caso não haja função injetada (modo sem Wails ou sem worker)
		s.handleUpdaterStatus(w, r)
		return
	}

	info, err := fn()
	status, currentInfo, errMsg := s.GetUpdaterStatus()
	if err != nil {
		status = "error"
		errMsg = err.Error()
	} else if info != nil {
		currentInfo = info
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"currentVersion": updater.AppVersion,
		"status":         status,
		"update":         currentInfo,
		"error":          errMsg,
	})
}

// GET /api/logs/path — retorna caminhos do log ativo
func (s *Server) handleLogsPath(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"logPath": logger.GetLogPath(),
		"logDir":  logger.GetLogDir(),
	})
}

// GET /api/logs/tail — retorna as últimas linhas do arquivo de log
func (s *Server) handleLogsTail(w http.ResponseWriter, r *http.Request) {
	logPath := logger.GetLogPath()
	if logPath == "" {
		http.Error(w, "log não inicializado", http.StatusNotFound)
		return
	}

	f, err := os.Open(logPath)
	if err != nil {
		http.Error(w, "falha ao abrir log: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		http.Error(w, "falha ao obter tamanho do log", http.StatusInternalServerError)
		return
	}

	const tailBytes = 64 * 1024 // 64 KB
	offset := int64(0)
	if fi.Size() > tailBytes {
		offset = fi.Size() - tailBytes
	}
	_, _ = f.Seek(offset, io.SeekStart)

	content, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "falha ao ler log", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"path":    logPath,
		"size":    fi.Size(),
		"content": string(content),
	})
}

// POST /api/logs/reveal — abre a pasta de logs no gerenciador de arquivos do SO
func (s *Server) handleLogsReveal(w http.ResponseWriter, r *http.Request) {
	logDir := logger.GetLogDir()
	if logDir == "" {
		http.Error(w, "pasta de log não disponível", http.StatusNotFound)
		return
	}

	if err := s.openPath(logDir); err != nil {
		http.Error(w, "falha ao abrir pasta de logs: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "dir": logDir})
}
