---
name: bnmp-cnj
description: >
  Consulta pública e extração de mandados de prisão e peças processuais no Banco Nacional
  de Medidas Penais e Prisões (BNMP 3.0 / 4.0 - portalbnmp.cnj.jus.br) via extensão browser-bridge.
  Use SEMPRE que o usuário pedir para consultar mandados de prisão, peças, alvarás, foragidos,
  ordens de prisão ou verificar a situação de pessoas físicas no BNMP do CNJ.
---

## Para QUANDO
Consulta pública e extração de mandados de prisão, alvarás e peças processuais no BNMP do CNJ (`portalbnmp.cnj.jus.br/#/pesquisa-peca`).

## Receita principal
1. `browser_act`: navegar para o portal:
   ```json
   {"steps": [{"navigate": "https://portalbnmp.cnj.jus.br/#/pesquisa-peca"}], "humanize": false}
   ```
2. `browser_watch`: aguardar detecção de reCAPTCHA ou formulário:
   ```json
   {"until": [{"appear": "iframe[src*='recaptcha/api2/anchor']"}, {"appear": "input[name='nomePessoa']"}], "budgetMs": 15000}
   ```
3. **Superação de reCAPTCHA** (se redirecionado para `#/captcha/`):
   `browser_act`: clicar no checkbox com cadência humana:
   ```json
   {"steps": [{"click": ".recaptcha-checkbox-border", "frame": "recaptcha/api2/anchor"}], "humanize": true}
   ```
   `browser_watch`: aguardar liberação e redirecionamento para o formulário de pesquisa:
   ```json
   {"until": [{"appear": "input[name='nomePessoa']"}], "budgetMs": 20000}
   ```
4. `browser_act`: preencher formulário e submeter pesquisa (campos Angular/PrimeNG):
   ```json
   {"steps": [
     {"fill": "input[name='nomePessoa']", "text": "<NOME_COMPLETO>"},
     {"click": "button[type='submit']", "text": "Pesquisar"}
   ], "once": true, "humanize": true}
   ```
5. `browser_watch`: aguardar tabela de mandados ou mensagem negativa:
   ```json
   {"until": [{"appear": "p-table"}, {"appear": "text=Não foram encontrados mandados"}], "budgetMs": 30000}
   ```
6. `browser_extract`: ler tabela de resultados ou certidão negativa:
   ```json
   {"table": "p-table table", "fields": ["numeroPeca", "nomePessoa", "situacao", "dataExpedicao", "orgaoExpedidor", "peca", "acoes"]}
   ```

## Variações
- **Busca por CPF:** no passo 4, preencher `input[name="numeroCpf"]` com 11 dígitos (máscara automática `000.000.000-00`).
- **Busca por Documento Estrangeiro:** preencher `input[name="numeroDocumento"]` (sem máscara, aceita documento estrangeiro como cédula paraguaia, ex.: `"4382666"`).
- **Outros campos suportados:** `input[name="numeroIndividuo"]` (RJI), `input[name="nomeMae"]`, `input[name="alcunha"]`, `input[name="dataNascimento"]` (`dd/mm/aaaa`), `input[name="numeroProcesso"]`, `input[name="numeroPeca"]`.
- **Nova busca na mesma sessão:** clique em `button[type="button"]` com texto exato `"Limpar"` (ou `button` com texto `"Voltar"` na tela de resultados) — não requer novo reCAPTCHA.

## Armadilhas do site
- **reCAPTCHA Enterprise:** se abrir desafio visual de imagens (grade de fotos), notifique imediatamente o usuário para resolver o desafio visual no navegador.
- **Botões só-de-ícone:** botões como "Limpar" e "Voltar" possuem variantes só com ícone (texto vazio); utilize seletor exato de texto `"Limpar"` ou `"Voltar"` ou limpe os inputs diretamente.
- **Certidão Negativa formal:** mensagem `"Não foram encontrados mandados de prisão ou de internação pendentes de cumprimento para: [termo]. Pesquisa realizada em [data] às [hora]."` certifica formalmente a inexistência de mandados.
- **Estratégia de busca dupla:** para suspeitos estrangeiros ou com homônimos, faça sempre duas passagens: 1ª por `nomePessoa` e 2ª por `numeroDocumento`.

## Fallback legado
Se o fluxo novo falhar, use as tools browser_get_content ou browser_get_interactives como antes.
