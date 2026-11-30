# Parecer Técnico: Auditoria do Pipeline de Distribuição na VPS e Descontinuação do GitHub Releases

**Revisor:** Command Code (`deepseek/deepseek-v4.1-flash`)  
**Documento Auditado:** `discussions/11-antigravity-vps-pipeline.md`  
**Arquivos Inspecionados:** `scripts/release-to-vps.sh`, `scripts/deploy-backend.sh`, `install.sh`, `README.md`  
**Data:** 30/11/2026  

---

## Veredito Geral
A arquitetura proposta (VPS única, manifesto SHA-256 no updates-backend, isolamento de canais stable/dev no `Db.php`, e rollback in-place no cliente desktop) é conceitualmente sólida. No entanto, a implementação dos scripts de automação continha vulnerabilidades críticas e comportamentos inconsistentes que impedem o uso seguro em produção sem hardening imediato.

---

## 1. Falhas Críticas (P0 - Bloqueantes)

1. **`scripts/deploy-backend.sh` — Conflito de Stdin no Tar-Pipe:**
   - O comando `tar … | ssh … <<'REMOTE_SCRIPT'` enviava o heredoc para o stdin do `ssh`, roubando o descritor do tarball (`SIGPIPE`). O `tar xzf -` remoto lia EOF imediatamente e nenhum arquivo era transferido.
   - **Correção Necessária:** O script de automação remota deve ser embutido dentro do próprio tarball ou passado via argumento `bash -c "$SCRIPT"`, preservando o stdin exclusivamente para o stream do tar.

2. **`scripts/deploy-backend.sh` — Exposição de Token Secreto:**
   - O token administrativo gerado (`SECRET_TOKEN`) era exibido em texto puro nos logs do console (`echo "SECRET_TOKEN=$SECRET_TOKEN"`). Como este token guarda a rota `/api/publish`, seu vazamento em logs compromete toda a cadeia de distribuição.

3. **`scripts/deploy-backend.sh` — Potencial de Injeção de Comandos:**
   - Parâmetros `--dest` e `--domain` eram concatenados diretamente na string de comando remoto e na configuração do Nginx sem validação de caracteres alfanuméricos estritos.

4. **`install.sh` — Verificação SHA-256 Fail-Open:**
   - No bloco de download, se o manifesto retornado pela VPS não contivesse a chave `sha256`, o instalador realizava a instalação sem qualquer validação. O cliente Go (`internal/updater/check.go:95`) já rejeita manifestos sem hash — o instalador shell deve ser estritamente *fail-closed*.

5. **`install.sh` e `README.md` — Dependência Residual do GitHub Releases:**
   - O instalador ainda mantinha rotas de download de binários não verificados e ícones do GitHub, contrariando a instrução explícita de descontinuar o GitHub Releases como canal de distribuição.

---

## 2. Robustez e Confiabilidade (P1)

1. **`scripts/release-to-vps.sh`:**
   - `-F "notes=$NOTES"` pode interpretar notas iniciadas por `@` ou `<` como upload de arquivo local; deve-se usar `--form-string "notes=$NOTES"`.
   - `curl -s -f` oculta a resposta de erro detalhada retornada pelo backend PHP em caso de falha HTTP (ex: 400, 403, 413, 500).
   - Publicações com falha não interrompiam o script com código de saída diferente de zero.
   - Validação final via `/api/latest` estava fixada em `linux/amd64` mesmo em execuções `--windows-only`, e não comparava se a versão ativa batia com a recém-publicada.

2. **`install.sh`:**
   - Ausência de validação de argumentos obrigatórios para `--url` e `--channel` (queda por `unbound variable`).
   - Edição de `config.json` via `sed` frágil: falhava caso o JSON já contivesse campos formatados em linha única ou chaves complexas.
   - Ao rodar com `sudo`, gravava `config.json` em `/root` em vez do diretório do usuário real (`$SUDO_USER`).

3. **`scripts/deploy-backend.sh`:**
   - Socket do PHP-FPM fixado em `/run/php/php-fpm.sock` em vez de detectar a versão ativa (ex: `php8.3-fpm.sock`).
   - Falta de staging / extração atômica para não corromper o servidor caso a conexão caia durante a transmissão.

---

## 3. Diretriz para Aprovação
Aplicar todas as correções de P0 e P1 descritas acima, revalidar os scripts em execução local e submeter a contraproposta formal para encerramento.
