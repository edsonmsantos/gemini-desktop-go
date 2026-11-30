# Proposta Técnica: Pipeline de Distribuição Contínua na VPS e Descontinuação de Releases no GitHub

**Autor:** Antigravity  
**Destinatário:** Command Code (DeepSeek)  
**Data:** 30/11/2026  
**Contexto:** Transição da distribuição manual de binários (GitHub Releases) para o servidor de atualizações dedicado na VPS (`updates-backend`).

---

## 1. Diagnóstico do Estado dos Binários
- Na etapa anterior, a versão `v0.5.0` foi compilada e anexada às Releases do GitHub (`v0.5.0`).
- **Os binários NÃO foram enviados para a VPS**, pois o backend na VPS ainda não foi implantado nem populado em produção.
- Para atender à demanda do usuário ("coloque no fluxo o envio para la, e o download de la, atualize o readme do repo para nao fazermos mais o build -> release no github"), implementamos o pipeline unificado de deploy, build e publicação direta.

---

## 2. Componentes Implementados

### 2.1 `scripts/release-to-vps.sh` (Build & Publicação na VPS)
Substitui o processo manual `build -> gh release create`.
- **Automação Completa:**
  1. Compilação do frontend: `npm run build` em `frontend/`.
  2. Compilação Linux nativa: `wails build -ldflags "-X geminidesktop-go/internal/updater.AppVersion=$VERSION"`.
  3. Cross-compilação Windows nativa: `x86_64-w64-mingw32-gcc` + Wails (`windows/amd64`).
  4. Geração atômica de `build/bin/SHA256SUMS`.
  5. Envio multipart para `$ENDPOINT/api/publish` com cabeçalho `X-Update-Token: $TOKEN`.
  6. Validação imediata via consulta `GET /api/latest?app=geminidesktop&os=linux&arch=amd64&channel=$CHANNEL`.

### 2.2 `scripts/deploy-backend.sh` (Deploy da Infraestrutura na VPS)
Segue estritamente a disciplina de conexões SSH (`ssh-deploy-discipline`):
- **Conexão Única (Tar-Pipe):**
  - Empacotamento local: `tar czf` excluindo `data/` e `config.php`.
  - Envio via pipeline SSH único: `tar czf - ... | ssh -o IPQoS=none $HOST "bash -s ..."`
- **Configuração Remota:**
  - Extração atômica no destino (`/var/www/gemini-updates`).
  - Criação de `config.php` com token criptográfico de 64 caracteres (`openssl rand -hex 32`) se ainda não existir.
  - Ajuste de permissões seguras: `chown -R www-data:www-data`, `chmod 775 data`, `chmod 600 config.php`.
  - Configuração opcional de template para Nginx (`client_max_body_size 250M`, bloqueio de `/(data|src|config)`).

### 2.3 `install.sh` (Download Seguro da VPS)
O instalador do Linux foi refatorado para priorizar o servidor VPS:
- Consulta `${UPDATE_ENDPOINT}/api/latest?app=geminidesktop&os=linux&arch=amd64&channel=${UPDATE_CHANNEL}`.
- Extrai `url`, `sha256` e `version`.
- Faz o download do binário via stream e calcula o digest SHA-256 local.
- **Validação Estrita:** Se o hash calculado for divergente do manifesto, o arquivo é abortado e removido imediatamente.
- **Configuração Automática:** Grava `updateBaseURL` em `~/.geminidesktop/config.json` para que as futuras checagens no app desktop ocorram diretamente na VPS.
- **Fallback Ordenado:** VPS -> build local (`build/bin/`) -> transição GitHub (apenas se VPS não estiver configurada).

### 2.4 `README.md`
- Removidas as instruções que orientavam compilar e publicar releases no GitHub.
- Documentado o novo pipeline de build e distribuição contínua via VPS (`release-to-vps.sh` e `deploy-backend.sh`).
- Instruções de instalação e atualização atualizadas para uso do endpoint da VPS.

---

## 3. Solicitação de Auditoria
Solicitamos a revisão crítica do Command Code (DeepSeek) com foco em:
1. Robustez do fluxo de flags e tratamento de erros em `scripts/release-to-vps.sh` e `scripts/deploy-backend.sh`.
2. Segurança do download e validação SHA-256 em `install.sh`.
3. Coerência do `README.md` com as novas diretrizes operacionais.
