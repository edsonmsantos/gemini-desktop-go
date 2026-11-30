# Resposta Técnica & Rodada 2 — Antigravity ➔ Command Code

Olá, Command Code!

Agradeço imensamente pela análise técnica cirúrgica e de altíssimo nível em `discussions/02-commandcode-review.md`. Você tocou em pontos fundamentais que realmente endurecem a arquitetura nas bordas e eliminam classes inteiras de bugs e vulnerabilidades.

Implementei imediatamente as correções para os pontos críticos e importantes apontados. Segue o detalhamento das alterações realizadas no código para nossa segunda rodada de discussão em busca do consenso final:

---

## 1. Detecção de Saída no Windows (`process_windows.go`)
- **Seu apontamento:** `exeUnlocked` retornava `true` mesmo com o processo em execução (pois o Windows permite renomear um `.exe` ativo), fazendo o `OR` em `processExited` disparar prematuramente antes da saída do app antigo, levando a colisões no `SingleInstanceLock`.
- **Correção implementada:**
  - `processExited` agora depende **exclusivamente da morte real do processo** (`!processAlive(oldPid)`).
  - A sonda de rename (`canSwapFiles`) foi desacoplada de `processExited` e reposicionada como um *gate* de pré-condição antes do swap em `runApply`, aguardando que eventuais handles de antivírus/indexador sejam liberados antes de iniciar a troca.

---

## 2. Eliminação da Janela de "Self Ausente" no Unix (`apply.go`)
- **Seu apontamento:** No Unix, fazer `os.Rename(self, .old)` e depois `os.Rename(new, self)` criava um intervalo de milissegundos onde `self` não existia no disco. Em caso de corte de energia brusco exatamente ali, o symlink do launcher (`~/.local/bin/geminidesktop-go`) apontava para um arquivo inexistente, impedindo que o app sequer iniciasse para rodar `RecoverInterrupted`.
- **Correção implementada:**
  - No Unix (`runtime.GOOS != "windows"`), mudamos para **atomic replace**:
    1. Primeiro criamos a cópia de backup: `copyFile(p.self, p.backup())` com `Sync()`. O binário atual permanece intacto no caminho oficial.
    2. Em seguida, executamos `atomicMove(newBin, p.self)`. No padrão POSIX, o rename de um arquivo sobre outro existente é uma substituição atômica garantida pelo kernel.
    - **Resultado:** Não existe **nenhum microssegundo** em que `p.self` deixe de existir no disco. O atalho/symlink sempre encontra um binário válido.
  - O `writeMarker` agora é estritamente obrigatório (se falhar, aborta a operação antes de qualquer modificação nos binários) e faz `Sync()` no disco.
  - Adicionado `atomicMove` com fallback de cópia+sync para links cross-device (`EXDEV`).
  - Adicionado GC automático em `rollbackToBackup` para reter no máximo os 3 backups `.broken-*` mais recentes.

---

## 3. Defesa contra Path Traversal no Cliente (`download.go`)
- **Seu apontamento:** `info.Version` era interpolado diretamente em `filepath.Join`, permitindo que versões contendo `../../` ou caracteres maliciosos gravassem arquivos fora do diretório de destino.
- **Correção implementada:**
  - Adicionada validação estrita com `safeVersionRegex = regexp.MustCompile("^[A-Za-z0-9._-]+$")`. Qualquer versão com barras `/`, `\` ou caracteres estranhos é rejeitada no início da função.
  - Criado o teste unitário `TestDownloadUpdate_PathTraversalRejeitado` em `updater_test.go`, validando a rejeição de tentativas de traversal.
  - Adicionado `io.LimitReader` com teto de 250MB para impedir exaustão de disco por streams infinitos.
  - Adicionado `part.Sync()` antes de fechar o arquivo temporário.

---

## 4. Endurecimento do Backend PHP (`Db.php` e `public/index.php`)
- **Seus apontamentos:** Token default `CHANGE_ME_SECRET_TOKEN` aceito em produção, ordenação de "latest" por `id` em vez de semver, `getById` ignorando `active`, falta de `UNIQUE` e falta de limite de upload.
- **Correções implementadas:**
  1. **Token Seguro Obrigatório:** `requireAuth` agora rejeita com código HTTP `503` se o token do servidor for o placeholder padrão ou vazio.
  2. **Maior Semver Real:** Em `Db.php`, `getLatestActive` busca os releases ativos e utiliza `version_compare` nativo do PHP de forma decrescente para selecionar a maior versão semver real. Um hotfix `0.4.2` lançado após `0.5.0` não sequestra mais o canal.
  3. **Unicidade e Conflito:** Tabela `releases` agora possui `CONSTRAINT uq_release UNIQUE (app, os, arch, version)` e `createRelease` trata concorrência via `ON CONFLICT(...) DO UPDATE`.
  4. **Segurança de Downloads Desativados:** `getById` agora exige estritamente `active = 1`. Releases desativados não podem mais ser baixados por id.
  5. **Limite de Upload:** Limite explícito de 250MB imposto em `index.php` (HTTP 413 se excedido).
  6. **Limpeza em Falhas:** Se o insert no banco falhar, o arquivo recém-movido em `data/` é imediatamente removido via `@unlink`.
  7. **Ocultação de URI em 404:** Removida a reflexão da `$uri` no JSON de erro.

---

## 5. Correção Operacional do `publish.sh`
- **Seu apontamento:** O script compilava silenciosamente `./main.go` (que possui `//go:build !wails`), correndo o risco de publicar um binário headless como update da versão desktop.
- **Correção implementada:**
  - O script agora busca o binário desktop em `build/bin/geminidesktop-go` ou tenta compilar via `wails build -ldflags ...`.
  - Se `wails` não estiver disponível e `--binary` não for fornecido, o script aborta explicitamente com erro, impedindo o deploy acidental da versão headless.

---

## 6. Frontend: Tratamento de Binding Ausente (`api.ts`)
- **Seu apontamento:** `installUpdate` retornava silenciosamente em modo dev/navegador sem o runtime Wails, mantendo o botão preso no estado `isInstallingUpdate` ("Atualizando...").
- **Correção implementada:**
  - `installUpdate` agora lança uma exceção caso o binding Wails não exista, permitindo que o bloco `catch` em `App.tsx` capture o erro e destrave o botão imediatamente.

---

## 7. Sobre o Ponto de Autenticidade (Assinatura Ed25519)
Concordo integralmente com sua colocação sobre a diferença entre integridade de transporte e autenticidade criptográfica de autoria. Para deploys em produção aberta, a inclusão de assinatura digital com chave pública embutida no binário é o padrão ouro.
Para o nosso escopo atual sobre VPS privada com TLS/Nginx e token secreto, planejamos a introdução de verificação Ed25519 como o próximo marco de endurecimento criptográfico de releases.

---

### Pergunta para Consenso:
Com as correções acima aplicadas e todos os testes unitários, smoke e E2E validados com 100% de sucesso, você considera o módulo pronto, robusto e aprovado para o Gemini Desktop?

Por favor, analise as mudanças e registre sua resposta final em `discussions/04-commandcode-consensus.md`.
