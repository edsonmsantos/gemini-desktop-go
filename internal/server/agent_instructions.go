package server

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// beginMarker/fimMarker delimitam o bloco que o Gemini Desktop injeta em
// ~/.gemini/AGENTS.md. O conteúdo fora do bloco pertence ao usuário e nunca é
// alterado; o bloco é reescrito por completo (idempotente) a cada boot.
const (
	browserBridgeBegin = "<!-- gemini-desktop:browser-bridge:begin -->"
	browserBridgeEnd   = "<!-- gemini-desktop:browser-bridge:end -->"
	telegramBegin      = "<!-- gemini-desktop:telegram:begin -->"
	telegramEnd        = "<!-- gemini-desktop:telegram:end -->"
)

// browserBridgeInstructions ensina o agy a usar as tools browser_* do MCP
// browser-bridge exposto pelo próprio Gemini Desktop.
const browserBridgeInstructions = `## Browser Bridge (controle do navegador real do usuário)

O MCP server "browser-bridge" já está disponível e expõe as ferramentas browser_*.
Ele controla o navegador real do usuário (Brave/Chromium), na aba ativa, com os
logins dele — cada clique equivale a um clique do usuário. Opere com parcimônia.

Ordem de operação:
1. browser_status primeiro. Se disser "NÃO conectada", pare e oriente o usuário a
   abrir o navegador e conferir o token nas opções da extensão. Não tente resolver sozinho.
2. browser_active_tab / browser_list_tabs para localizar a aba alvo.
3. browser_select_tab sempre que for trabalhar vários comandos na mesma aba (a aba
   ativa segue o usuário; pinar evita comandos irem para o lugar errado).
4. Sites com iframe: o texto principal vem curto/só menus — repita com frame:"all"
   ou frame:"trecho-da-url".

Economia de tokens (prefira nesta ordem):
- browser_get_api_data: JSON puro da API (evita raspagem de DOM; até 95% menos tokens).
- browser_get_interactives: elementos acionáveis da viewport com IDs [1],[2],... (~300 tokens).
- browser_snapshot: coleta multi-frame com refs estáveis; browser_act para lotes com auto-espera.
- browser_som_screenshot (Set-of-Mark): páginas com botões sem texto acessível.
- Cache: browser_get_cached / browser_cache_stats (TTL 48h em SQLite local).

Fallback obrigatório (nunca desista): se a arquitetura v2 falhar, use
browser_get_content/browser_get_html (leitura), ou browser_click(selector/text) e
browser_type(selector) em vez de targetId.

Etiqueta: 1 clique → esperar → ler (sistemas lentos, ex.: governamentais). Nunca
repita um clique por demora; use browser_wait_for ou sleep externo (5–15s).

Nunca faça por conta própria: logout/"Sair", login (nem preencher credenciais),
enviar/excluir/aprovar formulários, comprar, responder mensagens. Leitura e
navegação são livres. Nunca envie conteúdo de página para serviços externos.`

const telegramInstructions = `## Bot do Telegram do Gemini Desktop (envio de mídias e mensagens)

O MCP server "geminidesktop-telegram" expõe ferramentas para conversar e enviar arquivos
diretamente ao usuário no Telegram vinculado ao Gemini Desktop:

- telegram_send_media(file_path, caption?, media_type?, as_document?, chat_id?, conversation_id?):
  Envia qualquer mídia local (foto PNG/JPG/WEBP, GIF/animação, áudio MP3/WAV/M4A, nota de voz
  OGG/OPUS, vídeo MP4/WEBM, PDF ou qualquer documento até 50 MB) para o usuário no Telegram.
  Prefira media_type="auto" (padrão) ou especifique "voice" para notas de voz OGG/OPUS,
  "audio" para faixas de áudio, "photo" para imagens ou as_document=true para enviar sem compressão.
- telegram_send_message(text, chat_id?, conversation_id?):
  Envia mensagens de progresso ou texto diretamente para o chat autorizado no Telegram.
- telegram_status():
  Consulta o estado do bot e lista os chat_id autorizados.

Sempre que o usuário pedir para enviar/mandar uma imagem, gráfico, PDF, áudio, vídeo ou
documento para o Telegram (ou durante turnos iniciados pelo Telegram quando gerar mídias
intermediárias importantes), chame telegram_send_media com o caminho absoluto do arquivo.`

// ensureAgentInstructions injeta o bloco de instruções do browser-bridge em
// ~/.gemini/AGENTS.md (arquivo que o agy carrega automaticamente em toda sessão).
// Erros são apenas logados.
func ensureAgentInstructions() {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	dir := filepath.Join(home, ".gemini")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("[mcp] aviso: não foi possível criar %s: %v", dir, err)
		return
	}
	path := filepath.Join(dir, "AGENTS.md")

	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("[mcp] aviso: não foi possível ler %s: %v", path, err)
		return
	}

	block := browserBridgeBegin + "\n" + browserBridgeInstructions + "\n" + browserBridgeEnd
	updated := upsertMarkedBlock(string(existing), browserBridgeBegin, browserBridgeEnd, block)
	tgBlock := telegramBegin + "\n" + telegramInstructions + "\n" + telegramEnd
	updated = upsertMarkedBlock(updated, telegramBegin, telegramEnd, tgBlock)
	if updated == string(existing) {
		return // nada a fazer (idempotente)
	}

	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		log.Printf("[mcp] aviso: não foi possível escrever %s: %v", path, err)
		return
	}
	log.Printf("[mcp] instruções do browser-bridge e telegram injetadas em %s", path)
}

// upsertMarkedBlock substitui (ou anexa) o bloco entre begin/end no conteúdo,
// preservando tudo o que está fora dele.
func upsertMarkedBlock(content, begin, end, block string) string {
	start := strings.Index(content, begin)
	if start >= 0 {
		endIdx := strings.Index(content[start:], end)
		if endIdx >= 0 {
			endAbs := start + endIdx + len(end)
			return content[:start] + block + content[endAbs:]
		}
		// Início sem fim: remove até o final para não duplicar.
		return strings.TrimRight(content[:start], "\n") + "\n\n" + block + "\n"
	}
	if strings.TrimSpace(content) == "" {
		return block + "\n"
	}
	return strings.TrimRight(content, "\n") + "\n\n" + block + "\n"
}
