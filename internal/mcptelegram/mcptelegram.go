// Package mcptelegram expõe ferramentas MCP via stdio para o agente ACP enviar
// mídias (fotos, áudios, voz, vídeos e documentos) e mensagens ao Telegram
// usando a instância em execução do Gemini Desktop.
package mcptelegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type runtimeEndpoint struct {
	URL   string
	Token string
}

type sendMediaArgs struct {
	FilePath       string `json:"file_path"`
	Caption        string `json:"caption"`
	MediaType      string `json:"media_type"`
	AsDocument     bool   `json:"as_document"`
	ChatID         int64  `json:"chat_id"`
	ConversationID string `json:"conversation_id"`
}

type sendMessageArgs struct {
	Text           string `json:"text"`
	ChatID         int64  `json:"chat_id"`
	ConversationID string `json:"conversation_id"`
}

func defaultRuntimePath() string {
	if env := strings.TrimSpace(os.Getenv("GEMINIDESKTOP_RUNTIME_FILE")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "geminidesktop", "runtime.json")
	}
	return filepath.Join(home, ".geminidesktop", "runtime.json")
}

func loadRuntimeEndpoint() (runtimeEndpoint, error) {
	if envURL := strings.TrimRight(strings.TrimSpace(os.Getenv("GEMINIDESKTOP_URL")), "/"); envURL != "" {
		return runtimeEndpoint{
			URL:   envURL,
			Token: strings.TrimSpace(os.Getenv("GEMINIDESKTOP_TOKEN")),
		}, nil
	}

	raw, err := os.ReadFile(defaultRuntimePath())
	if err != nil {
		return runtimeEndpoint{}, fmt.Errorf("Gemini Desktop não está acessível (%w); abra o app primeiro", err)
	}
	var cfg struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return runtimeEndpoint{}, fmt.Errorf("runtime.json inválido: %w", err)
	}
	if cfg.Port <= 0 {
		return runtimeEndpoint{}, errors.New("porta inválida no runtime.json")
	}
	return runtimeEndpoint{
		URL:   fmt.Sprintf("http://127.0.0.1:%d", cfg.Port),
		Token: strings.TrimSpace(cfg.Token),
	}, nil
}

func callDesktopAPI(ctx context.Context, method, path string, body any) ([]byte, error) {
	ep, err := loadRuntimeEndpoint()
	if err != nil {
		return nil, err
	}

	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, ep.URL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ep.Token != "" {
		req.Header.Set("X-Gemini-Token", ep.Token)
	}

	httpClient := &http.Client{Timeout: 2 * time.Minute}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("falha ao conectar ao Gemini Desktop em %s: %w", ep.URL, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBytes))
		if msg == "" {
			msg = resp.Status
		}
		return nil, fmt.Errorf("%s", msg)
	}
	return respBytes, nil
}

func textResult(text string, isErr bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: isErr,
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}
}

// NewServer cria o servidor MCP do Telegram para o Gemini Desktop.
func NewServer(version string) *mcp.Server {
	if version == "" {
		version = "1.0.0"
	}
	instructions := "Use telegram_send_media para enviar imagens, áudios/voz, vídeos, PDFs ou documentos ao usuário pelo Telegram, " +
		"telegram_send_message para enviar texto intermediário e telegram_status para consultar chats vinculados."

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "geminidesktop-telegram",
		Version: version,
	}, &mcp.ServerOptions{
		Instructions: instructions,
	})

	server.AddTool(&mcp.Tool{
		Name:        "telegram_send_media",
		Description: "Envia um arquivo de mídia local (foto PNG/JPG/WEBP, GIF, áudio MP3/WAV/M4A, nota de voz OGG/OPUS, vídeo MP4/WEBM, PDF ou documento até 50 MB) para o usuário no Telegram.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"file_path": map[string]any{
					"type":        "string",
					"description": "Caminho absoluto (ou relativo ao workspace) do arquivo a enviar.",
				},
				"caption": map[string]any{
					"type":        "string",
					"description": "Legenda opcional da mídia (até 1024 caracteres).",
				},
				"media_type": map[string]any{
					"type":        "string",
					"enum":        []string{"auto", "photo", "document", "audio", "voice", "video", "animation"},
					"description": "Tipo de mídia no Telegram. Padrão 'auto' detecta pela extensão.",
				},
				"as_document": map[string]any{
					"type":        "boolean",
					"description": "Se true, envia como documento original sem compressão (útil para PNGs pesados ou arquivos).",
				},
				"chat_id": map[string]any{
					"type":        "integer",
					"description": "ID numérico do chat de destino (opcional; se omitido, envia para o chat ativo do turno ou único chat vinculado).",
				},
				"conversation_id": map[string]any{
					"type":        "string",
					"description": "ID da conversa atual (opcional; ajuda a selecionar o chat e evitar reenvio automático duplicado).",
				},
			},
			"required": []string{"file_path"},
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args sendMediaArgs
		if req != nil && req.Params != nil && len(req.Params.Arguments) > 0 {
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return textResult("Argumentos inválidos: "+err.Error(), true), nil
			}
		}
		if strings.TrimSpace(args.FilePath) == "" {
			return textResult("file_path é obrigatório", true), nil
		}

		payload := map[string]any{
			"filePath":       args.FilePath,
			"caption":        args.Caption,
			"mediaType":      args.MediaType,
			"asDocument":     args.AsDocument,
			"chatId":         args.ChatID,
			"conversationId": args.ConversationID,
		}
		raw, err := callDesktopAPI(ctx, http.MethodPost, "/api/telegram/send-media", payload)
		if err != nil {
			return textResult("Falha ao enviar mídia no Telegram: "+err.Error(), true), nil
		}
		return textResult(string(raw), false), nil
	})

	server.AddTool(&mcp.Tool{
		Name:        "telegram_send_message",
		Description: "Envia uma mensagem de texto/Markdown diretamente ao chat autorizado do usuário no Telegram (útil para avisos de progresso ou mensagens longas acompanhadas de mídia).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{
					"type":        "string",
					"description": "Texto da mensagem a enviar.",
				},
				"chat_id": map[string]any{
					"type":        "integer",
					"description": "ID numérico do chat de destino (opcional).",
				},
				"conversation_id": map[string]any{
					"type":        "string",
					"description": "ID da conversa atual (opcional).",
				},
			},
			"required": []string{"text"},
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args sendMessageArgs
		if req != nil && req.Params != nil && len(req.Params.Arguments) > 0 {
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return textResult("Argumentos inválidos: "+err.Error(), true), nil
			}
		}
		if strings.TrimSpace(args.Text) == "" {
			return textResult("text é obrigatório", true), nil
		}

		payload := map[string]any{
			"text":           args.Text,
			"chatId":         args.ChatID,
			"conversationId": args.ConversationID,
		}
		raw, err := callDesktopAPI(ctx, http.MethodPost, "/api/telegram/send-message", payload)
		if err != nil {
			return textResult("Falha ao enviar mensagem no Telegram: "+err.Error(), true), nil
		}
		return textResult(string(raw), false), nil
	})

	server.AddTool(&mcp.Tool{
		Name:        "telegram_status",
		Description: "Consulta o estado do Bot do Telegram no Gemini Desktop e lista os chats pareados autorizados (com seus chat_id e conversa ativa).",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint: true,
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		raw, err := callDesktopAPI(ctx, http.MethodGet, "/api/telegram/status", nil)
		if err != nil {
			return textResult("Falha ao consultar status do Telegram: "+err.Error(), true), nil
		}
		return textResult(string(raw), false), nil
	})

	return server
}

// Serve inicia o servidor MCP do Telegram via transporte stdio.
func Serve(ctx context.Context, version string) error {
	server := NewServer(version)
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// Run é o entrypoint do subcomando "mcp-telegram".
func Run(version string) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := Serve(ctx, version); err != nil {
		_, _ = os.Stderr.WriteString("mcp-telegram: " + err.Error() + "\n")
		os.Exit(1)
	}
}
