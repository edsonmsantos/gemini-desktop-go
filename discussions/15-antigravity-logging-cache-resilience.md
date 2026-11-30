# 15 — Arquitetura de Logging Persistente, Cache Inteligente de Atualizações e Resiliência (v0.5.4)

**Data:** 30/11/2026  
**Autor:** Antigravity Agent  
**Versão:** 0.5.4  
**Contexto:** Diagnóstico e resolução de interrupções na auto-atualização, introdução de sistema de logs em arquivo e cache de binários.

---

## 1. Diagnóstico do Problema Original

Nas versões preliminares de teste (v0.5.2 e v0.5.3), usuários relataram que ao fechar e reabrir o aplicativo o alerta de atualização não era imediatamente exibido.

A investigação do ambiente identificou três causas-raiz combinadas:

1. **Janela de Download em Segundo Plano:**
   - O binário nativo possui ~18 MB.
   - O processo de download levava entre 1 e 2,5 minutos dependendo da latência de rede.
   - Enquanto o download ocorria, a interface não fornecia indicação visual de que a versão mais recente já havia sido detectada e estava sendo baixada.
   - Quando o usuário encerrava o app em menos de 1 minuto, a conexão de download era abortada.

2. **Inexistência de Cache de Binário Pré-Baixado:**
   - Ao iniciar qualquer download, o método `DownloadUpdate` executava `cleanupStaleDownloads(destDir)`, removendo qualquer arquivo `.new` ou `.part` anterior.
   - Se o usuário reabrisse o aplicativo, o download era forçado a reiniciar do zero.

3. **Perda de Logs em Inicializações Gráficas:**
   - O aplicativo emitia logs apenas via `stderr`/`stdout`.
   - Quando iniciado pelo lançador do sistema operacional (desktop icon ou menu de aplicativos), o `stderr` era descartado ou ficava oculto em logs de sessão X11 (`.xsession-errors`).

---

## 2. Solução Implementada

### 2.1 Subsistema Unificado de Logging (`internal/logger`)
- **Pacote:** `geminidesktop-go/internal/logger`
- **Destinos simultâneos:** `io.MultiWriter(os.Stderr, fileWriter)`.
- **Caminho principal:**
  - Linux/Unix: `~/.geminidesktop/logs/geminidesktop.log`
  - Windows: `%APPDATA%\geminidesktop\logs\geminidesktop.log`
  - Portátil/Dev: Espelhamento automático ao lado do `.exe` caso a pasta seja gravável.
- **Rotação:** Caso o arquivo exceda 10 MB, é rotacionado de forma atômica para `geminidesktop.log.old`.
- **Formatação:** Data, hora com microssegundos, versão do app, PID, arquitetura e caminho do executável gravados no cabeçalho.

### 2.2 Cache Criptográfico no Updater (`internal/updater`)
- Antes de iniciar a requisição HTTP de download:
  1. Verifica se `finalPath` (`geminidesktop-go-%s-%s-%s.new`) já existe no diretório de updates.
  2. Confere tamanho (`fi.Size() == info.Size`).
  3. Calcula e valida digest SHA-256 (`verifyFileSHA256`).
  4. Valida magic bytes do cabeçalho executável (`ELF` no Linux, `MZ` no Windows).
  5. Se válido, retorna o caminho do cache **imediatamente (0.00s)**, dispensando tráfego de rede.
- O método `cleanupStaleDownloads` preserva o binário da versão atual caso ele já esteja completo.

### 2.3 Endpoints REST de Status e Logs
| Método | Endpoint | Função |
|---|---|---|
| `GET` | `/api/updater/status` | Retorna versão atual, status (`idle`, `checking`, `downloading`, `ready`, `error`) e dados da release |
| `POST` | `/api/updater/check` | Dispara verificação imediata sob demanda |
| `GET` | `/api/logs/path` | Retorna caminhos absolutos do arquivo e pasta de logs |
| `GET` | `/api/logs/tail` | Devolve os últimos 64 KB do arquivo de log ativo |
| `POST` | `/api/logs/reveal` | Abre a pasta de logs no gerenciador de arquivos nativo do SO |

### 2.4 Interface Reativa no Frontend
- **Carregamento Inicial (`loadInitialData`):** Consulta `/api/updater/status` ao montar. Se a atualização já estiver baixada em cache, exibe o banner imediatamente sem depender do timing do WebSocket.
- **Feedback de Download:** Se o status for `downloading`, o banner exibe: *"Baixando atualização vX.Y.Z em segundo plano..."*.
- **Modal de Configurações:**
  - Botão **"Verificar atualizações agora"** com feedback em tempo real.
  - Botão **"📁 Abrir pasta de logs"** com chamada ao endpoint `/api/logs/reveal` ou binding Wails `RevealLogsFolder`.

---

## 3. Matriz de Verificação e Testes

- `internal/logger`: Testes unitários `TestLogger_Init` e `TestLogger_Rotation` passando.
- `internal/updater`: Teste `TestDownloadUpdate_CacheHit` validando reutilização imediata sem requisição de rede.
- `internal/server`: Testes `TestUpdater_StatusAndCheck` e `TestLogs_PathTailAndReveal` cobrindo todos os endpoints novos.
- Compilação cruzada Wails: Linux AMD64 e Windows AMD64 compilados e publicados no VPS com sucesso.
