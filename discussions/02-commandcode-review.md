# Review Técnico — Mecanismo de Auto-Atualização do Gemini Desktop

**Revisor:** Command Code
**Documento revisado:** `discussions/01-antigravity-pitch.md`
**Arquivos inspecionados:** `internal/updater/{apply,download,check,semver,version,process_windows,process_unix}.go`, `internal/updater/updater_test.go`, `updates-backend/public/index.php`, `updates-backend/src/Db.php`, `updates-backend/{publish.sh,config.example.php,README.md}`, `internal/config/config.go`, `main_wails.go`, `main.go`, `install.sh`, `frontend/src/{App.tsx,api.ts,components/UpdateBanner.tsx}`.

---

## Sumário Executivo

A arquitetura é sólida e, o mais importante, **falha segura**: em praticamente todos os caminhos de erro o app antigo permanece intacto e há rollback. A separação cliente/backend, a verificação tripla no download, o swap por `rename` e a recuperação por marker são decisões corretas. Os testes unitários e o E2E com o backend PHP real são um diferencial real de qualidade.

Onde encontrei problemas não foi na "espinha dorsal", e sim nas **bordas**:

1. **Windows:** a técnica funciona no caminho feliz (o Windows *permite* renomear um executável em execução), mas `exeUnlocked` é um **detector de saída incorreto** e a lógica `OR` em `processExited` pode disparar o swap **antes** de o app antigo morrer.
2. **Janela de self ausente:** a recuperação (`RecoverInterrupted`) é um **problema do ovo e da galinha** — se o power-off acontecer entre os dois `rename`, o `self` some e o launcher (symlink/atalho) não consegue iniciar o app para executar a recuperação.
3. **Autenticidade ≠ integridade:** o SHA-256 vem pelo mesmo canal; sobre HTTP (ou MITM) ele **não protege contra updates maliciosos**, só contra corrupção. Falta assinatura.
4. **Backend:** token default perigoso, seleção de "latest" por `id` e não por semver, ausência de unicidade/transação e falta de limite de upload.
5. **Path traversal no cliente:** `info.Version` é usado cru no nome do arquivo baixado — um manifest malicioso pode escapar do diretório de destino via `+../../`.

### Tabela de severidade

| # | Achado | Severidade | Onde |
|---|--------|------------|------|
| 1 | `exeUnlocked` + `OR` detectam "saída" prematuramente no Windows | **Alto** | `process_windows.go`, `apply.go` (`processExited`) |
| 2 | Janela sem `self` + recuperação inalcançável se o launcher aponta para `self` | **Alto** | `apply.go` (`runApply`/`recoverInterrupted`), `install.sh` |
| 3 | Sem assinatura de release; hash confiado pelo mesmo canal | **Alto** | `check.go`/`download.go` |
| 4 | `info.Version` não sanitizado no caminho do arquivo (traversal) | **Alto** | `download.go` |
| 5 | `publish.sh` compila `./main.go` (headless) como artefato de update | **Alto (operacional)** | `publish.sh` |
| 6 | Token default `CHANGE_ME_SECRET_TOKEN` aceito em produção | **Alto** | `index.php`, `config.example.php` |
| 7 | "Latest" = maior `id`, não maior semver | **Médio** | `Db.php` |
| 8 | Download sem limite de tamanho (disk exhaustion) | **Médio** | `download.go` |
| 9 | Sem retry/resume; timeout total de 10 min sem watchdog de progresso | **Médio** | `download.go` |
| 10 | Sem `fsync` nem re-verificação do hash em disco antes do swap | **Médio** | `download.go`/`apply.go` |
| 11 | Rename cross-volume (EXDEV) sem fallback | **Médio** | `apply.go` |
| 12 | Marker best-effort: swap destrutivo mesmo se o marker falhar | **Médio** | `apply.go` (`runApply`) |
| 13 | Risco de downgrade/confusão por `version` não-regular e `id` ordering | **Médio** | `Db.php`/`check.go` |
| 14 | Supervisão por tempo, não por "pronto" (falsos negativos: app sobe quebrado) | **Médio** | `apply.go` |
| 15 | Backend sem UNIQUE/transação/rate-limit/audit e sem cap de upload | **Médio** | `index.php`/`Db.php` |
| 16 | Frontend fica preso em "Atualizando..." quando binding ausente | **Baixo** | `api.ts`/`App.tsx` |

---

## Tópico 1 — Robustez do Swap no Windows

### O que a técnica acerta

Vale corrigir uma intuição comum: **o Windows permite renomear um executável em execução** (o loader mantém o *section object* aberto em memória; o nome do arquivo deixa de ser o que importa). O que o Windows **não** permite é **apagar ou sobrescrever** o arquivo em execução. É exatamente por isso que a estratégia `rename(self, .old)` → `rename(new, self)` é viável: o segundo passo cria um arquivo em um *nome livre* (o antigo foi renomeado), e não um overwrite.

Portanto, no caminho feliz, o swap **funciona** no Windows. O `.old` será removido com sucesso só depois que o helper (que roda a partir daquele inode) sair — no Unix isso é unlink de inode aberto, no Windows o `Remove` só conclui quando o handle fechar. Detalhe: no sucesso, o helper está rodando a partir do binário **antigo** (renomeado para `.old`); remover `.old` enquanto o helper ainda executa funciona no Unix (inode persiste) e no Windows fica "delete pending" até o helper terminar. Não quebra, mas é frágil por dependência implícita.

### Problema real: `exeUnlocked` não mede o que o comentário diz

```
func processExited(p applyPaths, oldPid int) bool {
    if exeUnlocked(p.self) { return true }   // <-- curto-circuita
    return !processAlive(oldPid)
}
```

Como renomear um executável **em execução** é permitido no Windows, a sonda `rename(self, .updlock)` **pode ter sucesso mesmo com o app antigo ainda vivo**. O `return true` então **curto-circuita a checagem do PID**, e `waitForProcessExit` conclui que o app antigo "saiu" antes de ele realmente ter saído.

Consequências:
- O helper faz o swap e **relança o novo binário enquanto o antigo ainda está rodando**.
- O novo processo bate no `SingleInstanceLock` (`main_wails.go`), que sinaliza a instância existente e **encerra** → `child.done` fecha rápido → `rollbackToBackup` → restaura o antigo. Resultado: **update falha de forma intermitente** (seguro, mas quebrado), ou, em corrida, duas instâncias disputam SQLite e porta 8399.
- No sentido oposto, `exeUnlocked` pode retornar `false` por **lock de terceiros** (antivírus/EDR que abre o `.exe` sem `FILE_SHARE_DELETE`, indexador, backup) e, nesse caso, você cai no `!processAlive` — mas se o PID já morreu e o AV segura o handle, o loop espera os **30s inteiros** e aborta.

Ou seja, a sonda de rename é um **bom teste de "posso renomear agora?"** (pré-condição do swap), mas um **péssimo teste de "o processo morreu?"**.

### Recomendação

Separar os dois conceitos e usar **AND**, com o PID como fonte primária:

```go
// processExited: o processo morreu de verdade?
func processExited(p applyPaths, oldPid int) bool {
    return !processAlive(oldPid) // fonte da verdade
}
```

E antes do swap, um *gate* de renomeabilidade (a sonda atual), com retry curto:

```go
// waitNameFree: espera o arquivo poder ser renomeado (AV, handles residuais)
```

Ideal no Windows: abrir o processo com `SYNCHRONIZE` e usar `WaitForSingleObject(handle, timeout)` — o kernel sinaliza o término sem *polling* e sem risco de reuso de PID (o handle fixa a identidade do processo). Note também que `processAlive` inline hoje retorna `false` se `OpenProcess` falhar por **access denied** (processo vivo mas protegido) e `true` se `GetExitCodeProcess` falhar — assimetria que pode gerar decisões erradas; com handle + `WaitForSingleObject` isso desaparece.

### Outros casos de borda no Windows

- **Antivírus / SmartScreen/EDR:** o `.exe` recém-escrito em `~/.geminidesktop/updates` pode ser escaneado e o `rename` falhar com *sharing violation*. Como o código aborta antes de tocar no app, é seguro — mas o usuário não recebe feedback (só `last-update-error.txt`). Considere retry com backoff (ex.: 5 tentativas × 500ms) antes de desistir.
- **Elevação/permissões:** se o app estiver em `C:\Program Files` (ou `/opt` no Linux via `install.sh` como root — ver `install.sh` linhas 63-75), o usuário comum **não** tem permissão de escrita no diretório → `rename` falha com *access denied* permanentemente. Isso precisa estar documentado: **auto-update só funciona em instalação por-usuário**. Alternativa: detectar e oferecer reexecução elevada, ou instalar em `%LOCALAPPDATA%`.
- **Cross-volume (EXDEV):** `newBin` fica em `~/.geminidesktop/updates` e `self` no diretório de instalação. Se estiverem em volumes diferentes (perfil em outro drive, instalação em `D:`), `rename` falha com `ERROR_NOT_SAME_DEVICE`. `os.Rename` no Go mapeia para `MoveFileEx`, que não move entre volumes. **Não há fallback.** Solução: baixar/estagiar o novo binário **no mesmo diretório de `self`** (ex.: `self + ".new"`) e só então renomear — garante mesmo volume e atomicidade, além de eliminar a dependência de `UpdatesDir`.

**Veredito do tópico:** a técnica de swap é válida e segura no Windows, mas `exeUnlocked` está sendo usado como sinal de saída — o que é incorreto — e a lógica `OR` deve virar `AND`/`WaitForSingleObject`. Não é "a forma ideal"; é uma pré-condição útil combinada com o detector errado.

---

## Tópico 2 — Janela de Supervisão de 10 Segundos

### O que o código realmente mede

A supervisão espera `child.done`, fechado por `cmd.Wait()` — ou seja, ela mede **"o processo continua vivo?"**, não **"o processo iniciou saudável?"**. Isso tem duas implicações importantes:

- **Discos lentos NÃO geram falso positivo.** Um app que demora 20s para abrir continua vivo; `cmd.Wait` só retorna no término. Então a preocupação do pitch com "discos lentos" está mal endereçada: lentidão não dispara rollback.
- **O risco real é o oposto: falsos *negativos*.** O `startup` do Wails (`main_wails.go`) trata quase todas as falhas com `log.Printf` — erro de cliente ACP, de SQLite, de bind da porta e do bridge **não encerram o processo**. Logo, um build que sobe uma janela mas está funcionalmente quebrado (sem backend, sem agente, sem bridge) **passa nos 10s como "saudável"** e o `.old` é apagado. Aí não há mais rollback.

### Falsos positivos que realmente importam

- **Conflito de porta/socket:** se o novo processo tentar `bind` em 8399 enquanto o antigo ainda libera, pode falhar. Hoje isso só loga, mas variações (ou futuras mudanças) que façam `Fatal` gerariam rollback de um build bom.
- **Single instance lock residual:** como visto no Tópico 1, se o swap ocorrer com o antigo vivo, o novo encerra imediatamente → rollback (falso positivo).
- **Saída legítima e rápida:** se o usuário (ou outro launcher) inicia uma segunda instância durante a janela, o novo pode encerrar por *single instance* e ser interpretado como crash.

### Recomendação: handshake explícito de "pronto"

Trocar o `sleep`-de-10s por um **sinal de saúde**:

1. O app novo, ao concluir o `startup` com sucesso (servidor ouvindo, store aberto, bridge iniciado), grava `~/.geminidesktop/boot-ok.json` com `{version, pid, ts}` **ou** escreve um byte no `stdout`/pipe herdado do helper.
2. O helper espera até N segundos por esse sinal. Se o processo morrer **ou** o sinal não chegar no prazo → rollback.
3. Isso separa "vivo" de "pronto" e cobre tanto crash imediato quanto subida quebrada.
4. **Manter o `.old` além de 10s:** apague-o apenas após o app gravar "boot-ok" com a nova versão (e, idealmente, após alguns boots bem-sucedidos). Assim um crash aos 12s ainda tem para onde voltar.
5. **Proteção contra crash-loop:** se o app novo morrer repetidas vezes, um contador em disco evita ficar alternando entre duas versões quebradas.

Backup adicional: um watchdog de boot (`--supervised-by <pid>`) no próprio app, que se auto-encerra se o helper não confirmar — útil para detectar "subiu e travou".

**Veredito do tópico:** 10s é um *timeout* razoável de sobrevivência, mas o critério é o errado (liveness, não readiness). Discos lentos não são o problema; **sobe-quebrado-mas-vivo** é. Handshake + retenção do `.old` são a correção.

---

## Tópico 3 — Segurança do Backend PHP

### O que está bom

- **SQL:** 100% *prepared statements* (`Db.php`); `id` é castado para `int`. Sem injeção.
- **Path traversal no download:** `preg_match('/^[A-Za-z0-9._-]+$/', $filename)` + `realpath` + `str_starts_with($canonical, $realDataDir . DIRECTORY_SEPARATOR)` — a checagem de prefixo com separador evita o clássico `data` vs `dataX`. Correto.
- **Autenticação timing-safe:** `hash_equals` para o token. Correto.
- **Fonte da verdade no servidor:** `hash_file`/`filesize` calculados no upload, não confiados do cliente. Correto.
- **Defesa em profundidade de arquivos:** `config.php` e `data/` fora de `public/`, ambos no `.gitignore`, e o `README` traz `location ~ ^/(data|src|config) { deny all; }` no Nginx. Boa postura.
- **`X-Content-Type-Options: nosniff`** global. Bom.

### Vulnerabilidades e lacunas

1. **Token default perigoso (Alto).** `index.php` faz fallback para `'CHANGE_ME_SECRET_TOKEN'` quando não há env/config. Um deploy esquecido aceita publishes/deactivates de qualquer um que conheça o literal. **Correção:** se o token for o placeholder, retornar 503 nas rotas autenticadas (ou abortar o boot), nunca comparar contra o default.
2. **Sem TLS obrigatório (Alto, sistêmico).** O token viaja em header; sobre HTTP é interceptável. O backend não tem como forçar TLS sozinho — precisa de Nginx com redirect 80→443 e HSTS. Deve ser requisito de deploy, não opcional.
3. **Ausência de assinatura (Alto).** Ver Tópicos 4 e 5 — o maior buraco não é o PHP, é o modelo de confiança.
4. **"Latest" por `id`, não por semver (Médio).** `ORDER BY id DESC LIMIT 1`. Se você publicar `0.4.2` depois de `0.5.0` (hotfix retroativo), um cliente em `0.4.0` recebe `0.4.2` e **nunca vê** o `0.5.0`, porque o cliente só compara contra o único manifest retornado. Corrija com `UNIQUE(app,os,arch,version)` e uma noção de canal/maior-versão (ordenar no cliente exigiria retornar todos; mais simples: manter um índice de "latest" por `(app,os,arch)` calculado por versão semver no publish, ou retornar a lista e deixar o cliente escolher o máximo).
5. **`getById` ignora `active` (Médio).** Um release desativado (ex.: build malicioso/quebrado) continua baixável por `id`. Se o objetivo de `deactivate` é conter um release ruim, ele também deve bloquear o download (`WHERE active = 1`) ou apagar o arquivo.
6. **Sem limite de upload (Médio).** `client_max_body_size 120M` no Nginx ajuda, mas o PHP não impõe cap próprio; `php.ini` pode divergir. Adicione checagem explícita de `$upload['size']` e rejeite acima do esperado.
7. **Sem `UNIQUE` nem transação (Médio).** `move_uploaded_file` seguido de `createRelease`: se o `INSERT` falhar, sobra arquivo órfão; publishes concorrentes da mesma versão geram linhas duplicadas. Envolva em transação e remova o arquivo no rollback; adicione `CREATE UNIQUE INDEX`.
8. **Escolha de arquivo por `id` sequencial (Baixo).** IDs enumeráveis permitem baixar qualquer release histórico. Não é sensível (binários públicos), mas se houver builds internos, use nomes opacos.
9. **Sem rate limiting / auditoria (Médio).** Publish/deactivate não registram quem/quando/o quê. Adicione log de auditoria e limite de tentativas por IP no Nginx.
10. **Permissões de diretório (Baixo).** `mkdir($dataDir, 0755)` e `chmod 0644`; o DB SQLite fica legível por qualquer usuário local. Use `0750`/`0640` e `www-data`.
11. **Mensagem de erro ecoa a URI (Baixo).** JSON com `$uri` refletida — inofensivo com `nosniff` + `application/json`, mas evite reflexão desnecessária.
12. **`readfile` e buffering (Baixo, ops).** Em produção, limpe buffers (`ob_end_clean`) e desligue gzip para `application/octet-stream`; considere suportar `Range` para habilitar retomada no cliente.

**Veredito do tópico:** para os vetores "clássicos" (SQLi, traversal, timing), a cobertura é boa. As falhas são de **operação/confiança**: default token, ausência de TLS obrigatório, ausência de assinatura e semântica de "latest". Path traversal está corretamente tratado **no servidor** — mas veja o Tópico 4: há um traversal **no cliente** que o backend não cobre.

---

## Tópico 4 — Resiliência a Conexões Ruins

### O que o código acerta

- Escrita em `.part` + `io.MultiWriter(part, hasher)`: se o `io.Copy` falhar no meio, o `.part` é removido. **Binário truncado nunca chega ao swap.** Correto.
- Verificação em três níveis (hash → tamanho → magic bytes) e `cleanupStaleDownloads` no início. Boa higiene.
- `downloadHTTPClient` sem `Timeout` fixo, com deadline via contexto — decisão correta para downloads grandes.

### Lacunas

1. **"Integridade" não é "autenticidade" (Alto).** O SHA-256 vem do manifest, que vem do **mesmo canal**. Se o servidor for HTTP (ou houver MITM), o atacante serve binário **e** hash juntos: a verificação passa e você instala malware. O hash protege contra **corrupção de rede/disco**, não contra **adulteração**. **Correção indispensável:** assinar o manifest/binário (Ed25519 ou minisign) com a chave privada no servidor e embutir a **chave pública no binário**. O cliente valida a assinatura antes de qualquer verificação de hash. Exija `https://` (recuse `http://` fora de `localhost`) e restrinja redirects para não permitir downgrade (`CheckRedirect`).
2. **Path traversal via `info.Version` (Alto).** Em `download.go`:
   ```go
   finalPath := filepath.Join(destDir,
       fmt.Sprintf("geminidesktop-go-%s-%s-%s.new", info.Version, runtime.GOOS, runtime.GOARCH))
   ```
   `info.Version` não é sanitizado. `splitSemver` descarta `+build` **para comparação**, então `1.2.3+../../evil` é aceito como `1.2.3` e o `filepath.Join` **resolve os `..` e escapa de `destDir`**. Um manifest comprometido (ver item 1) escreve fora do diretório. **Correção:** validar `info.Version` com `^[A-Za-z0-9._+-]+$` e rejeitar `getLatest`/`Download` que contenham `/` ou `\`; nunca usar a string crua em caminho.
3. **Download sem limite de tamanho (Médio).** `io.Copy(io.MultiWriter(part, hasher), resp.Body)` grava até o contexto expirar. Um servidor/MITM pode enviar gigabytes e encher o disco antes do hash falhar. Use `io.LimitReader(resp.Body, info.Size+slack)` e falhe se `n > info.Size` (quando `Size > 0`).
4. **Sem retry/resume (Médio).** Numa conexão instável que cai a 90%, perde-se tudo e o usuário fica sem aviso ("ignora silenciosamente"). Para 17-20 MB em links ruins, isso é comum. Adicione **retries com backoff exponencial + jitter** e, idealmente, **resume via `Range`** (o hash do arquivo completo valida a reassemblagem).
5. **Sem watchdog de progresso (Médio).** O timeout de 10 min é total; um servidor que "goteja" bytes mantém a conexão até o limite. Um *idle timeout* (ex.: abortar se nenhum byte por 30s) é mais adequado que o teto total.
6. **Sem `fsync` nem re-verificação em disco (Médio).** Após `io.Copy`, o hash é validado a partir do `hasher` em memória, e o `rename(part→final)` não é seguido de `fsync` (arquivo e diretório). Em queda de energia, o arquivo final pode estar truncado/corrompido **sem** nova checagem antes do swap. Faça `f.Sync()`, `fsync` do diretório e, no helper, **re-verifique o hash do arquivo em disco** imediatamente antes do `rename`.
7. **Redirects livres (Baixo).** O `http.Client` padrão segue até 10 redirects; um `https→http` derruba o TLS silenciosamente. Force `CheckRedirect` para exigir `https` e host esperado.
8. **`Content-Length` não conferido antes (Baixo).** Comparar `resp.ContentLength` com `info.Size` cedo permite abortar antes de baixar tudo.

**Veredito do tópico:** a estratégia `.part` + `MultiWriter` **garante** que um binário corrompido por queda de conexão não chega ao swap — isso está correto e bem testado. Mas ela não cobre **autenticidade**, **disco cheio**, **queda no meio da gravação** (`fsync`) e **path traversal**. São quatro camadas distintas que o pitch trata como uma só.

---

## Tópico 5 — Sugestões de Melhorias e Pontos de Atenção

### Críticos

1. **Assinatura de releases (Ed25519/minisign)** com chave pública embutida; valide a assinatura do manifest e/ou do binário. Isso resolve o Tópico 4.1 e o risco de servidor comprometido. Exija HTTPS e rejeite downgrades de esquema.
2. **Sanitizar `info.Version`** antes de compor caminhos (`download.go`). Aplicar também ao `notes` (limite de tamanho).
3. **Corrigir a detecção de saída no Windows:** `processExited = !processAlive(pid)`, `WaitForSingleObject` sobre handle, e sonda de rename apenas como gate do swap (com retry). Nunca `OR`.
4. **Corrigir o "ovo e galinha" da recuperação:** se o power-off cair entre os dois `rename`, o `self` desaparece e o launcher (`~/.local/bin/geminidesktop-go` → symlink, ver `install.sh:229-230`) **não inicia** para rodar `RecoverInterrupted`. Opções:
   - **Unix:** trocar para *atomic replace* — copiar `self`→`.old` e depois `os.Rename(new, self)` (sobrescreve atomicamente, sem janela sem `self`).
   - **Windows:** iniciar o helper a partir de uma **cópia** do executável (bootstrap), para que `self` **não** seja imagem de processo em execução; então dá para usar `MoveFileEx(..., MOVEFILE_REPLACE_EXISTING)` sem janela. Alternativa: um launcher estável (script/exe pequeno) que, se `self` não existir, restaura `.old` antes de executar.
   - Enquanto isso não for feito, `RecoverInterrupted` **não cumpre a promessa** de "nunca ficar sem app" nesse cenário específico.
5. **`publish.sh` compila o entrypoint errado (operacional, Alto).** Linha 50: `go build ... ./main.go` — mas `main.go` tem `//go:build !wails` (headless); o desktop é `main_wails.go` (`wails build`). O fallback silencioso publicaria um binário **headless** como update do desktop. O uso documentado com `--binary ../build/bin/geminidesktop-go` evita o problema, mas o fallback é uma armadilha. Remova o fallback ou faça-o usar `wails build` (e falhe explicitamente se a toolchain não existir).
6. **Injeção de versão no build do Wails.** `AppVersion` default `0.4.1` e `wails.json productVersion 0.4.1`; `wails build` **não** injeta `-ldflags -X`. Sem um passo de build que injete a versão, o app sempre se reporta `0.4.1` e entra em **loop de update perpétuo** (ou nunca atualiza). Coloque a versão em um único lugar (tag git) e injete no `wails build -ldflags`.

### Importantes

7. **Marker best-effort é contraditório.** Em `runApply`, se `writeMarker` falhar, o código **só loga e prossegue com o swap destrutivo**. Como o marker *é* a garantia de recuperação, falhar ao gravá-lo deveria **abortar** (ou, no mínimo, exigir que a escrita persista). Gravar com `fsync`.
8. **Cross-volume:** estagiar o novo binário em `dir(self)` (ex.: `self+".new"`) em vez de `~/.geminidesktop/updates`; garante mesmo volume e atomicidade. Se mantiver `UpdatesDir`, detecte `EXDEV` e faça cópia+fsync+rename local.
9. **Re-verificar em disco antes do swap:** passar `sha256`/`size` ao helper e conferir o arquivo imediatamente antes do `rename`.
10. **Supervisão por handshake** (Tópico 2) e retenção do `.old` até "boot-ok"; proteção contra crash-loop.
11. **Backend — semântica de "latest":** `UNIQUE(app,os,arch,version)`, seleção por maior versão semver (não `id`), e `getById` respeitando `active`.
12. **Backend — robustez:** transação `move_uploaded_file`+`INSERT` com rollback, cap de upload explícito, `chmod`/permissões mais restritas, rate limiting, log de auditoria, token default rejeitado.
13. **Retry/resume no download** com backoff + jitter e idle timeout; `LimitReader` por `Size`.
14. **Diagnóstico ao usuário:** erros de update só vão para `last-update-error.txt`. Exponha um "Última verificação/erro" na UI (sem alarmar) e um botão "Verificar agora".
15. **Re-checagem periódica:** o check roda **uma única vez** (~5s após o boot). Se a VPS estiver fora no boot, não há nova tentativa na sessão. Adicione checagem periódica (ex.: a cada 6h) + gatilho manual.

### Menores

16. **Frontend preso em "Atualizando...":** `installUpdate` retorna sem erro quando o binding Wails não existe (`api.ts:791-796`); `handleInstallUpdate` só reseta `isInstalling` no `catch`. Em modo browser/dev, o botão fica girando para sempre. Faça `installUpdate` lançar quando indisponível.
17. **`updates` no broadcast WS:** o evento envia `url`, `sha256`, `size` ao frontend, que só usa `version`/`notes`. Reduza a superfície.
18. **Acúmulo de `.broken-*`:** `rollbackToBackup` cria `self.broken-<ts>` e nunca limpa. Adicione GC (manter os N mais recentes).
19. **`waitForProcessExit` com reuso de PID:** `processAlive(oldPid)` pode confundir um PID reciclado; handle + `WaitForSingleObject` elimina.
20. **Um único AppVersion/versão:** unifique `version.go`, `wails.json`, tag e `install.sh` para evitar drift.
21. **Testes faltantes (cobertura boa, mas cega nos pontos críticos):** não há teste para (a) traversal via `Version`, (b) `EXDEV`/cross-volume, (c) download com corpo maior que `Size`, (d) erro de rede **no meio** do `io.Copy`, (e) comportamento Windows real de `exeUnlocked` (só há escapes por `runtime.GOOS`). Adicione CI no Windows para o swap.

### Sugestão de arquitetura (se quiser eliminar classes inteiras de bug)

- **Helper como cópia/bootstrap** em vez de rodar `self`: resolve simultaneamente o lock de imagem no Windows, a atomicidade do replace e a janela sem `self`.
- **Manifest assinado** + **binário assinado**: transforma o servidor em "untrusted transport".
- **Launcher estável** (um shim minúsculo em `~/.local/bin` / atalho Windows) que sempre existe e delega recuperação — a recuperação deixa de depender de o app estar lançável.

---

## Conclusão

A implementação demonstra maturidade incomum: **fail-safe por padrão**, testes reais (incluindo E2E com PHP) e separação limpa de responsabilidades. O que falta não é "mais código", é **endurecer as bordas**:

- **Corretude no Windows** (detecção de saída + janela sem `self`).
- **Modelo de confiança** (assinatura; hoje HTTPS+hash sozinhos não bastam).
- **Sanitização de entrada no cliente** (`Version` em caminho).
- **Semântica de versão no backend** (`UNIQUE` + maior semver, não maior `id`).
- **Fechar o pipeline de build** (`publish.sh`/`wails build`/ldflags) para não publicar o binário errado nem a versão errada.

Com os itens **1-6 da lista de críticos**, o mecanismo passa de "funciona no caminho feliz e falha seguro" para "funciona no caminho feliz, falha seguro **e** se recupera de crash/power-off em qualquer ponto", que é a promessa central do pitch.

---

### Fontes consultadas (semântica de lock de executável no Windows)

- [Renaming A Running Process' File Image On Windows — Stack Overflow](https://stackoverflow.com/questions/799656/renaming-a-running-process-file-image-on-windows)
- [Why can I rename a running executable, but not delete it? — Super User](https://superuser.com/questions/488127/why-can-i-rename-a-running-executable-but-not-delete-it)
- [Rename a running executable (exe) file — Stack Overflow](https://stackoverflow.com/questions/6695496/rename-a-running-executable-exe-file)
- [MoveFileExA function — Microsoft Learn](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-movefileexa)
