---
name: sigo-pcms
description: >
  Navegação e extração de dados do SIGO — Sistema Integrado de Gestão de Ocorrências
  da Polícia Civil de MS (sigo.ms.gov.br) — via extensão browser-bridge. Use SEMPRE que
  o usuário pedir detalhes de ocorrência, BO, boletim, envolvidos, vítima, autores,
  procedimentos instaurados, ficha/antecedentes de indivíduo, ou qualquer caso policial que
  esteja aberto no navegador — mesmo sem dizer "SIGO". Também para consultas no sistema
  (ocorrência, cidadão, veículos) e navegação cuidadosa em sistemas policiais lentos.
---

## Para QUANDO
Consultas de ocorrências policiais (`bo_consultado.php`) e antecedentes de indivíduos (`/consultaDeIndividuos/index.php`) no SIGO/PCMS. Extrai envolvidos, objetos apreendidos, histórico prisional e fotos oficiais.

## Receita principal
### Módulo 1: Consulta de Indivíduos (Ficha e Antecedentes)
1. `browser_act`: abrir formulário ou navegar direto para a SPA:
   ```json
   {"steps": [{"navigate": "https://www.sigo.ms.gov.br/consultaDeIndividuos/index.php"}], "humanize": false}
   ```
2. `browser_act`: escolher tipo de busca, preencher termo e disparar busca:
   ```json
   {"steps": [
     {"click": "[data-js-change-cidadao--type] a[data-value='cpf']"},
     {"fill": "#cidadao--term", "text": "<CPF_OU_NOME>"},
     {"click": "button.btn-primary[type='submit']", "text": "Buscar"}
   ], "once": true, "humanize": true}
   ```
3. **Modal de Matrícula (se surgir):**
   `browser_act`: `{"steps": [{"click": "button.btn-primary[action=\"go\"]"}], "once": true, "humanize": true}` (deixar campo de matrícula vazio).
4. `browser_watch`: aguardar retorno do backend Oracle/PHP:
   ```json
   {"until": [{"gone": "Buscando Indivíduos"}, {"appear": ".sg-cidadao--panel-item"}, {"appear": "text=Nenhum registro encontrado"}], "budgetMs": 90000}
   ```
5. `browser_act`: abrir ficha completa do cidadão pelo card ou hash direto:
   `{"steps": [{"click": "[data-js-visualizar]"}], "humanize": false}` (ou alterar hash `#vizualizar/<id_cidadao>`).
6. `browser_act` + `browser_watch`: expandir painéis de histórico (`#fatoEnvolvidoOcorrencia`, `#ocorrenciasPC`, `#movimentacoes`):
   - Clicar no botão toggle apenas se o texto contiver `"Exibir"`: `button[data-js-slide-toggle]`.
   - `browser_watch`: `{"until": [{"gone": ".panel-tables-loading"}], "budgetMs": 15000}`.
7. **Loop de Paginação (`.pagination`):** para painéis com mais de 10 registros, itere pelas páginas até a última:
   - Extraia a tabela atual via `browser_extract`.
   - `browser_act`: `{"steps": [{"click": ".pagination a[data-page='<PROXIMA_PAGINA>']"}], "humanize": false}`.
   - `browser_watch`: `{"until": [{"appear": ".pagination li.active"}], "budgetMs": 10000}` e repita a extração.
8. **Download e Indexação de Fotos dos Alvos:**
   - Inspecione as URLs no carrossel `.sg-cidadao--imagem.carousel` (`.carousel-inner .item[data-js-gallery]`).
   - Baixe as imagens com sessão usando `browser_fetch` para `<pasta>/imagens_alvos/<cpf>/foto_<n>.jpeg`.
   - Registre os metadados em `<pasta>/indice_imagens.json` (nome, CPF, RGI, id_sigo, URLs e caminhos locais).

### Módulo 2: Ocorrência Policial (`bo_consultado`)
1. No frame `bo_consultado.php`, ler aba **Ocorrência** (fatos, histórico, equipe).
2. `browser_act`: `{"steps": [{"click": ".itensMenuContainer li", "text": "Envolvidos"}], "humanize": false}` seguido de `browser_watch` `{"until": [{"appear": "#envolvidoBo"}], "budgetMs": 15000}`.
3. `browser_act`: `{"steps": [{"click": ".itensMenuContainer li", "text": "Objetos"}], "humanize": false}` seguido de `browser_watch` `{"until": [{"appear": "#objetoBo"}], "budgetMs": 15000}`.

## Variações
- **Tipos de busca em indivíduos:** `[data-js-change-cidadao--type] a[data-value="<tipo>"]` aceita `cpf`, `rg` (aceita documento estrangeiro), `nomeExato` e `nome` (parcial). O tipo ativo reflete no campo oculto `#cidadao--type`.
- **Nova pesquisa:** nunca dê F5/reload; clique no botão `"Nova Busca"` (`button.btn-default`).
- **Painéis complementares da ficha:** `#ocorrenciasPM`, `#relacionamentos`, `#organizacaoCriminosa`, `#mandados`, `#veiculos`.

## Armadilhas do site
- **Nunca clique em "Sair" e nunca faça reload (F5):** quebra a sessão do sistema corporativo.
- **Latência alta ("Buscando Indivíduos"):** o banco do SIGO pode levar de 30 a 60s. NUNCA classifique como inexistente por timeout precoce; espere até sumir `"Buscando Indivíduos"`. Só é negativo se exibir `"Nenhum registro encontrado"` ou `"0 Indivíduos(s)"`.
- **Confirmação de disparo:** se a busca rodou, a URL SPA atualiza para `#?cidadao--type=...&cidadao--term=...`.
- **Modal de Matrícula:** ao buscar, surge o modal de matrícula; clique diretamente em `button.btn-primary[action="go"]` com `once: true`.
- **Paginação obrigatória em fatos/boletins:** se não iterar em `.pagination a[data-page]`, crimes graves antigos (tráfico, homicídio) nas páginas seguintes serão completamente ignorados.
- **Divergências cadastro vs relato:** confirme placas e numerações de armas entre o texto da ocorrência e a tabela `#objetoBo`.

## Fallback legado
Se o fluxo novo falhar, use as tools browser_get_content ou browser_evaluate como antes.
