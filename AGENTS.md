# AGENTS.md — gemini-desktop-go

Diretrizes operacionais para agentes trabalhando no repositório `gemini-desktop-go`.

## 1. Checklist Obrigatório ao Atualizar / Publicar Nova Versão (`X.Y.Z`)

Sempre que preparar ou publicar uma atualização do aplicativo, execute **todo** o ciclo abaixo (nunca apenas um build parcial sem avisar pendências):

1. **Pré-requisitos antes do build**:
   - Confirmar que `internal/license/pubkey.txt` contém a chave pública Ed25519 da VPS (`andreia:/home/stivetec-gemini/htdocs/gemini.stivetec.com/config.php`), e **nunca** `PLACEHOLDER_NAO_CONFIGURADA`.
   - Atualizar a versão em `wails.json` (`info.productVersion`) e `internal/updater/version.go` (`AppVersion`).
   - Atualizar `updates-backend/public/app.html` (adicionar novo card de release `vX.Y.Z` no topo de `#novidades` com a badge `Versão atual`, removendo a badge da versão anterior). **Nunca mencione termos de licenciamento, bloqueios ou controle/limite de dispositivos** na seção `#novidades` ("Evolução contínua, direto no seu app") nem em textos voltados ao usuário na landing — destaque apenas funcionalidades e benefícios de uso.
   - Rodar os testes relevantes:
     - `go test -count=1 ./...` (recompilar `testdata/fake-acp-agent/fake-agent` antes se `testdata/` mudou)
     - `bash updates-backend/tests/license.sh`
     - `cd frontend && npm run build`

2. **Build e publicação (Linux + Windows + Instaladores + Landing) via `release-to-vps.sh`**:
   - Exportar `UPDATE_URL="https://gemini.stivetec.com"`, `UPDATE_TOKEN` (de `andreia:/home/stivetec-gemini/htdocs/gemini.stivetec.com/config.php`) e `VPS_SSH_HOST="andreia"`.
   - Executar:
     ```bash
     ./scripts/release-to-vps.sh --version X.Y.Z --notes "Resumo da versão"
     ```
   - O script automatiza:
     1. Build do frontend (`npm run build`).
     2. Build do binário **Linux** (`linux/amd64`).
     3. Build do binário **Windows** (`windows/amd64`, usando `x86_64-w64-mingw32-gcc` se presente ou Go WebView2Loader pure-Go).
     4. Geração do **instalador Windows NSIS** (`build/bin/GeminiDesktop-Setup-X.Y.Z.exe`) via `scripts/build-windows-installer.sh` + `build/windows/installer/geminidesktop.nsi` (requer `makensis`: `sudo apt install -y nsis`).
     5. Publicação de ambos os binários em `/api/publish` na VPS para o auto-updater.
     6. Sincronização em `public/` na VPS (`install.sh`, `GeminiDesktop-Setup-X.Y.Z.exe` + symlink `GeminiDesktop-Setup.exe`, e `app.html` com links `GeminiDesktop-Setup-*.exe` atualizados automaticamente via `sed`).
   - **Se `makensis` (`nsis`) não estiver instalado no host atual**: o script avisará que o `.exe` Setup não foi regerado. **Informe explicitamente o usuário** e não aponte a landing para um `GeminiDesktop-Setup-X.Y.Z.exe` inexistente até que `sudo apt install -y nsis` seja executado (ou o instalador seja gerado e enviado).

3. **Atualização do App Local + Deploy do Backend (se houver mudanças em `updates-backend/`)**:
   - Atualizar a instalação local no Linux com `./install.sh` (ou `./scripts/restart-local.sh` se aplicável).
   - Se houve alteração em PHP/HTML de `updates-backend/`, rodar também:
     ```bash
     ./scripts/deploy-backend.sh --host andreia --dest /home/stivetec-gemini/htdocs/gemini.stivetec.com --domain gemini.stivetec.com
     ```
     (Preserva `data/`, `config.php` e extras em `public/` como `app.html` e os `.exe`.)

4. **Validação obrigatória pós-deploy**:
   - Conferir HTTP `200` e conteúdo esperado em:
     - `https://gemini.stivetec.com/api/latest?app=geminidesktop&os=linux&arch=amd64&channel=stable`
     - `https://gemini.stivetec.com/api/latest?app=geminidesktop&os=windows&arch=amd64&channel=stable`
     - `https://gemini.stivetec.com/app.html`
     - `https://gemini.stivetec.com/install.sh`
     - `https://gemini.stivetec.com/GeminiDesktop-Setup-X.Y.Z.exe`

## 2. Notas Técnicas do Repositório

- **Instalador Windows (NSIS)**: `build/windows/installer/geminidesktop.nsi` + `scripts/build-windows-installer.sh` (instalador Inno Setup `geminidesktop.iss` / `build-windows-installer.ps1` é legado e foi substituído pelo NSIS).
- **Licenças + Dispositivos**: `internal/license/` usa Ed25519 (`pubkey.txt`) + `deviceId` derivado do hardware (`/etc/machine-id` no Linux, `MachineGuid` no Windows). Backend em `updates-backend/` controla `max_devices` e `license_devices`.
- **Keyring do `agy` no Linux**: `internal/agentauth/credential_linux.go` lê `org.freedesktop.secrets` (`service="gemini"`, `username="antigravity"`).
- **Testes com `fake-agent`**: após `git pull` que altere `testdata/fake-acp-agent/`, recompilar:
  ```bash
  go build -o testdata/fake-acp-agent/fake-agent ./testdata/fake-acp-agent/
  ```
