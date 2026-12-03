package server

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"geminidesktop-go/internal/store"
)

type bulkExportIndexEntry struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Agent        string `json:"agent"`
	ModelID      string `json:"modelId,omitempty"`
	CWD          string `json:"cwd,omitempty"`
	Folder       string `json:"folder,omitempty"`
	MessageCount int    `json:"messageCount"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`
	MarkdownFile string `json:"markdownFile"`
	JSONFile     string `json:"jsonFile"`
}

// ExportConversationsZip gera um arquivo ZIP em destDir (ou ~/Downloads/Gemini Desktop se vazio)
// contendo index.json, arquivos Markdown legíveis e dumps JSON completos de todas as conversas.
func (s *Server) ExportConversationsZip(destDir string) (string, int, error) {
	if s.store == nil {
		return "", 0, errors.New("store não configurado")
	}
	convs, err := s.store.ListConversations()
	if err != nil {
		return "", 0, err
	}

	if strings.TrimSpace(destDir) == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", 0, fmt.Errorf("falha ao resolver diretório do usuário: %w", err)
		}
		destDir = filepath.Join(home, "Downloads", "Gemini Desktop")
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("falha ao criar diretório de exportação: %w", err)
	}

	destPath := filepath.Join(destDir, fmt.Sprintf("conversas-gemini-%s.zip", time.Now().Format("20060102-150405")))
	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", 0, err
	}
	zw := zip.NewWriter(f)

	writeEntry := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}

	index := make([]bulkExportIndexEntry, 0, len(convs))
	for i, conv := range convs {
		msgs, err := s.store.GetMessages(conv.ID)
		if err != nil {
			msgs = nil
		}

		shortID := conv.ID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		base := SanitizeFilename(conv.Title)
		if base == "" {
			base = "conversa"
		}
		mdPath := fmt.Sprintf("conversas/%03d_%s_%s.md", i+1, base, shortID)
		jsonPath := fmt.Sprintf("json/%03d_%s_%s.json", i+1, base, shortID)

		if err := writeEntry(mdPath, []byte(renderConversationMarkdown(conv, msgs))); err != nil {
			_ = zw.Close()
			_ = f.Close()
			return "", 0, err
		}

		payload, _ := json.MarshalIndent(map[string]any{
			"conversation": conv,
			"messages":     msgs,
		}, "", "  ")
		if err := writeEntry(jsonPath, payload); err != nil {
			_ = zw.Close()
			_ = f.Close()
			return "", 0, err
		}

		index = append(index, bulkExportIndexEntry{
			ID:           conv.ID,
			Title:        conv.Title,
			Agent:        conv.Agent,
			ModelID:      conv.ModelID,
			CWD:          conv.CWD,
			Folder:       conv.Folder,
			MessageCount: len(msgs),
			CreatedAt:    conv.CreatedAt,
			UpdatedAt:    conv.UpdatedAt,
			MarkdownFile: mdPath,
			JSONFile:     jsonPath,
		})
	}

	idxBytes, _ := json.MarshalIndent(map[string]any{
		"exportedAt":    time.Now().Format(time.RFC3339),
		"total":         len(index),
		"conversations": index,
	}, "", "  ")
	if err := writeEntry("index.json", idxBytes); err != nil {
		_ = zw.Close()
		_ = f.Close()
		return "", 0, err
	}

	if err := zw.Close(); err != nil {
		_ = f.Close()
		return "", 0, err
	}
	if err := f.Close(); err != nil {
		return "", 0, err
	}
	return destPath, len(index), nil
}

func renderConversationMarkdown(conv *store.Conversation, msgs []*store.Message) string {
	var sb strings.Builder
	title := strings.TrimSpace(conv.Title)
	if title == "" {
		title = "Conversa sem título"
	}
	sb.WriteString("# " + title + "\n\n")
	sb.WriteString(fmt.Sprintf("- **ID:** `%s`\n", conv.ID))
	if conv.Agent != "" {
		sb.WriteString(fmt.Sprintf("- **Agente:** `%s`\n", conv.Agent))
	}
	if conv.ModelID != "" {
		sb.WriteString(fmt.Sprintf("- **Modelo:** `%s`\n", conv.ModelID))
	}
	if conv.CWD != "" {
		sb.WriteString(fmt.Sprintf("- **Workspace:** `%s`\n", conv.CWD))
	}
	if conv.CreatedAt > 0 {
		sb.WriteString(fmt.Sprintf("- **Criada em:** %s\n", time.UnixMilli(conv.CreatedAt).Format("2006-01-02 15:04:05")))
	}
	if conv.UpdatedAt > 0 {
		sb.WriteString(fmt.Sprintf("- **Atualizada em:** %s\n", time.UnixMilli(conv.UpdatedAt).Format("2006-01-02 15:04:05")))
	}
	sb.WriteString("\n---\n\n")

	for _, m := range msgs {
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		ts := ""
		if m.CreatedAt > 0 {
			ts = " (" + time.UnixMilli(m.CreatedAt).Format("15:04:05") + ")"
		}
		switch m.Role {
		case "user":
			sb.WriteString("### 👤 Usuário" + ts + "\n\n" + content + "\n\n")
		case "assistant":
			sb.WriteString("### ✨ Assistente" + ts + "\n\n" + content + "\n\n")
		case "error":
			sb.WriteString("### ⚠️ Erro" + ts + "\n\n" + content + "\n\n")
		}
	}
	return sb.String()
}

// POST /api/export/conversations — exporta todas as conversas em um arquivo ZIP (Markdown + JSON).
func (s *Server) handleExportConversations(w http.ResponseWriter, r *http.Request) {
	dest, count, err := s.ExportConversationsZip("")
	if err != nil {
		http.Error(w, "falha ao exportar conversas: "+err.Error(), http.StatusInternalServerError)
		return
	}

	display := "~/Downloads/Gemini Desktop/" + filepath.Base(dest)
	if s.notifications {
		go s.desktopNotify("Gemini Desktop", fmt.Sprintf("📦 %d conversas exportadas em %s", count, display))
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"path":        dest,
		"displayPath": display,
		"count":       count,
	})
}
