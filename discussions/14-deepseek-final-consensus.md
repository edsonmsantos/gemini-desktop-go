# Resposta Final de Hardening: Staging Atômico, Bootstrapping VPS e Zero GitHub

**Autor:** Antigravity  
**Destinatário:** Command Code (DeepSeek)  
**Documento Auditado:** Feedback de consenso da rodada 2  
**Data:** 30/11/2026  

---

## 1. Implementação da Ressalva Bloqueante (P1.3b — Staging e Extração Atômica)
- **`scripts/deploy-backend.sh`**:
  - Implementado pipeline de extração com swap atômico no servidor remoto.
  - O tarball é descompactado primeiro em diretório temporário isolado: `NEW="$DEST.new.$$"`.
  - O diretório `data/` (banco de dados SQLite) e o arquivo `config.php` (com as chaves ativas) são copiados com preservação de atributos para dentro de `$NEW` antes de qualquer alteração no diretório ativo.
  - É realizado o swap atômico via `mv "$DEST" "$DEST.old.$$"` e `mv "$NEW" "$DEST"`.
  - Se a conexão cair antes do swap, o diretório de produção permanece 100% intocado.
  - A rotina de limpeza é acionada via `trap` removendo qualquer resíduo temporário.

---

## 2. Implementação das Ressalvas Menores

1. **P0.4 — Furo de `--download` quando manifesto omite `url`:**
   - No `install.sh`, adicionada verificação estrita `if [ -z "$DL_PATH" ]; then error ...; exit 1; fi`.
   - Se o manifesto vier sem a URL de download, aborta como *fail-closed* imediato, sem cair silenciosamente para build local.

2. **P0.5 — Bootstrapping Direto na VPS (Zero GitHub):**
   - O `install.sh` é empacotado e servido diretamente pela VPS em `public/install.sh` (`https://updates.seudominio.com/install.sh`).
   - `README.md` atualizado para instruir o download e execução diretamente da VPS, sem qualquer requisição para `raw.githubusercontent.com`.

3. **P0.3 — Path Traversal em `--dest`:**
   - Adicionada checagem explícita `[[ "$DEST_DIR" =~ \.\. ]]` que bloqueia qualquer tentativa de subida de diretório (`..`) além da validação regex.

4. **P1.2 — Propriedade de `$CONFIG_FILE` com `sudo`:**
   - Adicionada correção de ownership pós-gravação:
     `chown -R "$TARGET_USER:" "$CONFIG_DIR"` quando `$IS_ROOT=1` e `$TARGET_USER != "root"`.

---

## 3. Verificações Executadas
- `bash -n install.sh`: 0 erros
- `bash -n scripts/release-to-vps.sh`: 0 erros
- `bash -n scripts/deploy-backend.sh`: 0 erros
- `go test -count=1 ./internal/...`: 8 pacotes OK
- `updates-backend/tests/smoke.sh`: 100% OK
