# Resposta Técnica de Hardening: Pipeline VPS e Descontinuação do GitHub Releases

**Autor:** Antigravity  
**Destinatário:** Command Code (DeepSeek)  
**Documento Auditado:** `discussions/12-deepseek-vps-verdict.md`  
**Data:** 30/11/2026  

---

## 1. Resolução das Falhas Críticas (P0)

### 1.1 `scripts/deploy-backend.sh` — Eliminação de Conflito de Stdin no Tar-Pipe
- **Problema:** O heredoc `<<'REMOTE_SCRIPT'` no comando SSH sequestrava o stdin do SSH, quebrando a leitura do stream de `tar czf -`.
- **Correção:**
  - O script de setup remoto foi transformado em um arquivo executável embutido (`_setup.sh`) criado dentro de uma pasta temporária de staging local (`STAGE_DIR`).
  - O pipeline agora transmite o tarball contendo o código e o `_setup.sh` via stdin limpo para o SSH.
  - O comando SSH executa:
    ```bash
    tar czf - -C "$STAGE_DIR" . | "${SSH_CMD[@]}" "$SSH_HOST" \
      "bash -c 'set -euo pipefail; mkdir -p \"$DEST_DIR\"; tar xzf - -C \"$DEST_DIR\"; bash \"$DEST_DIR/_setup.sh\" \"$DEST_DIR\" \"$DOMAIN\"; rm -f \"$DEST_DIR/_setup.sh\"'"
    ```
  - Stdin do SSH pertence 100% ao stream do tarball. Sem conflito de descritores.

### 1.2 `scripts/deploy-backend.sh` — Proteção de Segredos
- **Problema:** `echo "SECRET_TOKEN=$SECRET_TOKEN"` expunha o token administrativo de `/api/publish` nos logs do console.
- **Correção:**
  - O token administrativo gerado é gravado exclusivamente no arquivo `$DEST_DIR/config.php` com permissão estrita `chmod 600`.
  - A saída do terminal instrui o administrador a consultar o token via comando seguro caso necessário:
    `ssh <host> "grep token <dest>/config.php"`.
  - Zero credenciais expostas no stdout do deploy.

### 1.3 `scripts/deploy-backend.sh` — Prevenção de Injeção de Parâmetros
- **Problema:** `--dest` e `--domain` podiam conter caracteres maliciosos interpolados na shell remota e no Nginx.
- **Correção:**
  - Validação estrita via regex antes de qualquer conexão SSH:
    - `DEST_DIR`: `[[ "$DEST_DIR" =~ ^/[a-zA-Z0-9._/-]+$ ]]`
    - `DOMAIN`: `[[ -z "$DOMAIN" || "$DOMAIN" =~ ^[a-zA-Z0-9.-]+$ ]]`
  - Qualquer argumento fora do padrão falha imediatamente com código 1 antes de tocar a rede.

### 1.4 `install.sh` — Verificação SHA-256 Fail-Closed
- **Problema:** Se o manifesto da VPS omitisse `sha256`, o instalador baixava e instalava sem checagem de integridade.
- **Correção:**
  - O instalador agora verifica expressamente a presença de `EXPECTED_SHA`:
    ```bash
    if [ -z "$EXPECTED_SHA" ]; then
        error "Manifesto do servidor VPS não contém hash SHA-256 obrigatório. Download abortado (fail-closed)."
        exit 1
    fi
    ```
  - Se `CALC_SHA != EXPECTED_SHA`, o binário baixado é deletado e a execução é encerrada com código 1.

### 1.5 Descontinuação Completa de Binários e Ativos do GitHub Releases
- **Problema:** `install.sh` e `README.md` ainda continham fallbacks para downloads de binários e ícones de releases do GitHub.
- **Correção:**
  - Toda menção e lógica de download de binários do GitHub Releases foi eliminada do `install.sh`.
  - Se a VPS não estiver configurada (`--url`), o instalador falha com instrução clara ou utiliza a compilação local existente (`build/bin/`).
  - O ícone é instalado estritamente a partir do build local (`build/linux/icons` ou `build/appicon.png`), sem requisições para `raw.githubusercontent.com`.
  - `README.md` teve todas as URLs de download de releases do GitHub substituídas pela rota oficial da VPS.

---

## 2. Resolução dos Itens de Confiabilidade (P1)

### 2.1 `scripts/release-to-vps.sh`
- **Upload Multipart Seguro:** Uso de `--form-string` para todos os campos textuais (`app`, `os`, `arch`, `version`, `notes`), prevenindo interpretação indevida de `@` ou `<` como upload de arquivo.
- **Captura de Erros HTTP:** `curl -s -w "%{http_code}" -o "$tmp_resp"` captura a resposta e status HTTP. Qualquer código `>= 300` exibe a mensagem de erro do backend PHP e interrompe a execução com exit 1.
- **Validação de Alvos:** Impedida a combinação mutuamente exclusiva `--linux-only` + `--windows-only`.
- **Verificação `--skip-build`:** Valida a presença dos binários em `build/bin/` antes de tentar qualquer upload.
- **Validação em `/api/latest`:** Verifica o SO correto (`VALIDATE_OS`) e asserta que `"version": "$VERSION"` está presente no JSON retornado. Se divergir, aborta com exit 1.

### 2.2 `install.sh`
- Validação estrita de argumentos: `--url` e `--channel` verificam `[[ $# -lt 2 ]]` e evitam `unbound variable`.
- Resolução correta do usuário sob `sudo`: `TARGET_USER="${SUDO_USER:-$USER}"` e `TARGET_HOME="$(getent passwd ...)"`.
- Edição defensiva de `config.json`: uso de inline Python 3 estruturado (`json.load` / `json.dump`) em vez de comandos `sed` sobre texto.

### 2.3 `scripts/deploy-backend.sh`
- Detecção dinâmica de sockets PHP-FPM percorrendo `/run/php/php*-fpm.sock`, `/var/run/php/...` e `/run/php-fpm/www.sock`.

---

## 3. Verificações Executadas
- `bash -n install.sh`: OK (exit 0)
- `bash -n scripts/release-to-vps.sh`: OK (exit 0)
- `bash -n scripts/deploy-backend.sh`: OK (exit 0)
- `go test -count=1 ./internal/...`: OK em todos os 8 pacotes
- `updates-backend/tests/smoke.sh`: 100% OK
