# browser-bridge — por que existe apenas um binário

## Regra

O bridge é um **subcomando do próprio aplicativo**:

```
geminidesktop-go mcp-bridge
```

Não existe (nem deve existir) um binário `browser-bridge` avulso. O app registra
esse subcomando em `~/.geminidesktop/mcp.json` e nos clientes ACP a cada
inicialização.

## O problema que a limpeza resolve

Até dez/2026 era possível instalar o bridge à mão em `~/.local/bin/browser-bridge`
e registrá-lo em configs de agente (por exemplo `~/.gemini/config/mcp_config.json`,
usado pelo agy).

Esse binário **envelhece silenciosamente**: ele não é atualizado quando o app é
recompilado. O sintoma que apareceu:

```
⚠ INVALID_ARGUMENT (code 400):
GenerateContentRequest.tools[0].function_declarations[66]
  .parameters.properties[until]: missing field.
```

Causa: `browser_watch.until` era declarado como `type: "array"` **sem `items`**.
O Gemini rejeita arrays sem schema de item, e o turno inteiro falha. O código do
app já havia sido corrigido, mas o binário avulso continuava com o schema velho —
corrigir o código não tinha efeito porque o agy carregava o outro executável.

## Como a limpeza funciona

`internal/legacybridge.Cleanup()` roda em `SyncSharedMCP` (inicialização):

1. Procura `browser-bridge` em `~/.local/bin`, `~/bin` e ao lado do executável.
2. **Encerra** os processos daquele caminho (SIGTERM no Unix, `taskkill` no
   Windows) antes de apagar — um processo em execução mantém o arquivo aberto.
3. **Remove** o arquivo.
4. Nunca interrompe a inicialização: falhas apenas são registradas no log.

A detecção de processo verifica dois sinais, porque scripts e binários resolvem
de formas diferentes:

| Tipo | `/proc/PID/exe` | Como é detectado |
|---|---|---|
| Binário nativo (Go) | caminho do próprio bridge | link `exe` |
| Script com shebang | `/usr/bin/dash` | caminho em `cmdline` |

O executável em execução nunca é alvo (`sameFile`), mesmo que se chame
`browser-bridge`.

## Sincronização automática do agy

O agy mantém seu próprio registro (`~/.gemini/config/mcp_config.json`). Em vez de
editar o JSON à mão — que é o que permitia a divergência — o app agora chama a
CLI do agy na inicialização:

```
agy mcp add browser-bridge <exe> mcp-bridge
agy mcp add geminidesktop-telegram <exe> mcp-telegram
```

`internal/server/agy_mcp_sync.go` roda em segundo plano (são subprocessos e não
podem atrasar a UI). Usar a CLI em vez do JSON traz dois benefícios:

- **upsert nativo**: `agy mcp add` atualiza a entrada existente sem duplicar;
- **formato garantido**: não dependemos da estrutura interna do arquivo.

Os demais servidores do agy (gsc, reddit, sicap, blender, llm-wiki) são
preservados — só as duas entradas embutidas são tocadas.

### Detalhe que causou falha silenciosa

`NewClient("agy")` guarda `BinaryPath = "agy"` (nome, não caminho).
`os.Stat("agy")` falha porque não resolve pelo PATH — a sincronização retornava
sem fazer nada. Corrigido com `exec.LookPath` quando o valor não contém
separador de diretório.

## Sintoma de regressão

Se o erro `INVALID_ARGUMENT ... properties[until]` voltar:

```bash
# 1. Existe binário avulso?
ls -la ~/.local/bin/browser-bridge

# 2. Algum agente aponta para ele?
grep -r "browser-bridge" ~/.gemini/config/mcp_config.json

# 3. O bridge que roda agora é o do app?
pgrep -af "browser-bridge mcp|mcp-bridge"
```

O correto é `geminidesktop-go mcp-bridge`. Se aparecer
`~/.local/bin/browser-bridge mcp`, a limpeza não rodou — verifique o log
(`grep "binário legado" ~/.geminidesktop/logs/geminidesktop.log`).

## Testes

`internal/legacybridge/cleanup_test.go` cobre o cenário completo: processo em
execução → encerrado → arquivo removido. Também garante que o executável atual
nunca é apagado e que caminhos Windows são reconhecidos.
