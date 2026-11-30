---
name: anac-rab
description: >-
  Consulta de aeronaves por PREFIXO (marca) no Registro Aeronáutico Brasileiro (RAB/ANAC)
  em https://aeronaves.anac.gov.br/aeronaves/cons_rab.asp via browser-bridge. Coleta dados
  de identificação, operador/autorizações, proprietários e detalhes técnicos. Use SEMPRE que
  o usuário pedir consulta de aeronave pelo prefixo (ex.: PS-AVY, PR-SOW, PT-VTZ), verificação
  de situação no RAB, proprietário/operador de aeronave, gravames/legalidade ou montar
  dossiê aeronáutico em relatório HTML/Markdown.
---

## Para QUANDO
Consulta de aeronaves por prefixo/marca no Registro Aeronáutico Brasileiro (RAB/ANAC) em `cons_rab.asp`. Coleta identificação, operador/autorizações, proprietários, gravames e detalhes técnicos.

## Receita principal (3 chamadas — NÃO faça mais que isso)
1. `browser_navigate` direto por URL GET:
   `https://aeronaves.anac.gov.br/aeronaves/cons_rab.asp?tipo_pesquisa=marcas&textMarca=<PREFIXO>&selectHabilitacao=&selectIcao=&selectModelo=&selectFabricante=&textNumeroSerie=`
2. `browser_watch`: `{"until": [{"settle": 1000}], "budgetMs": 15000}`
3. `browser_extract` — **UMA única chamada; os 4 blocos coexistem no mesmo DOM**:
   ```json
   {"spec": {
     "sem_resultado": "body:has-text('Nenhuma aeronave encontrada')",
     "resumo": "#resumo",
     "operador": "#operador",
     "proprietario": "#proprietario",
     "detalhes_tecnicos": "#status"
   }}
   ```
   NÃO use snapshot, NÃO clique em abas (`button#*-tab`), NÃO use eval: o extract único já traz tudo.

## Variações
- **Busca via formulário em tela** (só se a URL direta falhar): `browser_act` `{"steps": [{"fill": "input[name=\"textMarca\"]", "text": "<PREFIXO>"}, {"click": ".btn-primary", "text": "Pesquisar"}], "once": true, "humanize": true}` + `browser_watch` `{"until": [{"settle": 1500}], "budgetMs": 20000}`.

## Armadilhas do site
- **"Nenhuma aeronave encontrada" = resposta válida:** prefixo extinto ou cancelado no RAB (ex.: PR-BRN). Não é erro; reportar que a aeronave não consta no RAB.
- **Campo `textNumeroSerie`:** manter vazio na consulta por marcas; não preencher por engano.
- **Resumo fora de tags comuns:** bloco `#resumo` não reside em `<main>` ou `<section>`.
- **Aba "Operadore(s)":** grafado sem 'h'; IDs `#operador`, `#proprietario` e `#status` são estáveis e coexistem no DOM (não recarregam).
- **Dados mascarados:** CPF de pessoa física vem mascarado (`075XXXXXXXX` em `#operador`, `075.***.***-**` em `#proprietario`); CNPJs vêm completos.
- **Campos críticos:** capturar código e descrição de GRAVAME (ex.: "15 - CLÁUSULA DE RESERVA DE DOMÍNIO") e situação do CVA (Certificado de Aeronavegabilidade, que pode estar vencido ou com C.A. cancelado).

## Fallback legado
Se o fluxo novo falhar, use as tools browser_get_content ou browser_evaluate como antes.
