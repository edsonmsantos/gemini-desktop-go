---
name: esaj-tjms
description: >
  Navegação, consulta de processos de 1º grau e extração de dados do e-SAJ do Tribunal de
  Justiça de Mato Grosso do Sul (esaj.tjms.jus.br - cpopg5) via extensão browser-bridge.
  Use SEMPRE que o usuário pedir para consultar processos judiciais por nome da parte,
  número do processo, documento, advogado ou OAB no TJMS, localizar o processo referente a
  um Boletim de Ocorrência (SIGO), ou salvar a tela de um processo em HTML.
---

## Para QUANDO
Consulta processual de 1º grau (cpopg5) e 2º grau (cposg5) no e-SAJ TJMS (`esaj.tjms.jus.br`), identificação de processos vinculados a Boletins de Ocorrência (SIGO) e extração de autos.

## Receita principal
1. `browser_act`: navegar para o formulário de consulta:
   ```json
   {"steps": [{"navigate": "https://esaj.tjms.jus.br/cpopg5/search.do"}], "humanize": false}
   ```
2. `browser_watch`: aguardar carregamento do formulário:
   ```json
   {"until": [{"appear": "#campo_NMPARTE"}, {"appear": "#cbPesquisa"}], "budgetMs": 20000}
   ```
3. `browser_act`: configurar pesquisa por Nome da Parte em todas as comarcas e submeter com token reCAPTCHA:
   ```json
   {"steps": [
     {"select": "#cbPesquisa", "value": "NMPARTE"},
     {"fill": "#campo_NMPARTE", "text": "<NOME_COMPLETO>"},
     {"click": "#botaoConsultarProcessos"}
   ], "once": true, "humanize": true}
   ```
4. `browser_watch`: aguardar listagem, tela do processo ou mensagem de ausência:
   ```json
   {"until": [{"appear": ".linkProcesso"}, {"appear": "#numeroProcesso"}, {"appear": ".mensagemAlerta"}], "budgetMs": 30000}
   ```
5. **Se redirecionou direto para o processo (`show.do`):**
   `browser_extract`: coletar dados do processo, delegacia e partes:
   ```json
   {"spec": {
     "numero": "#numeroProcesso",
     "classe": "#classeProcesso",
     "assunto": "#assuntoProcesso",
     "delegacia": "#dadosDaDelegacia",
     "partes": "#tablePartesPrincipais"
   }}
   ```
6. **Se retornou lista de processos:**
   `browser_extract`: extrair relação de processos:
   ```json
   {"table": "#listagemDeProcessos", "fields": [".linkProcesso", ".comarca", ".classeProcesso", ".assuntoProcesso"]}
   ```
7. *(Opcional)* Salvar cópia integral do processo em HTML/PDF via `browser_save` ou download com sessão `browser_fetch`.

## Variações
- **Busca por Documento / OAB / Processo:** selecionar em `#cbPesquisa` o valor correspondente (`DOCPARTE`, `NUMOAB`, `NUMPROC`, `NMADVOGADO`) e preencher o respectivo campo de entrada.
- **Consulta em 2º Grau:** mesmo fluxo e seletores em `https://esaj.tjms.jus.br/cposg5/search.do`.
- **Filtro de Comarca:** `#comboForo` com valor `-1` para "Todas comarcas" (padrão via select2 `#s2id_comboForo a.select2-choice` e label `#select2-chosen-1`).

## Armadilhas do site
- **Navegar direto com `dePesquisa` na URL NÃO funciona:** a página carrega o formulário vazio ou com `NUMPROC` residual; utilize sempre o preenchimento e clique em `#botaoConsultarProcessos` (onde o token reCAPTCHA é gerado).
- **Obrigatório alterar `#cbPesquisa`:** se não selecionar expressamente `NMPARTE`, a busca ocorre por número de processo e retorna vazio.
- **Falso positivo fonético:** pesquisas por nomes compostos podem exibir homônimos fonéticos semelhantes com redirecionamento direto para `show.do`. SEMPRE valide `#tablePartesPrincipais` ou `#tableTodasPartes` para confirmar que o alvo é parte no processo (Autor/Réu/Investigado).
- **Vínculo com BO do SIGO:** inspecione a seção DADOS DA DELEGACIA (`#dadosDaDelegacia`); o processo correspondente ao boletim conterá o número da ocorrência e delegacia de origem.
- **Coautores:** em casos com múltiplos réus (ex.: flagrantes por tráfico/drogas), todos constam na tabela expandida de partes ("Mais").

## Fallback legado
Se o fluxo novo falhar, use as tools browser_get_content ou browser_get_html como antes.
