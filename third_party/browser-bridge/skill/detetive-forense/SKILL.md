---
name: detetive-forense
description: >
  Navegação, autenticação e extração de dados da plataforma Detetive Forense
  (detetiveforense.com) via extensão browser-bridge. Use SEMPRE que o usuário pedir
  para buscar dados, CPF, CNPJ, veículos, endereços, parentes, telefones, empresas
  ou dossiê de pessoas físicas e jurídicas na ferramenta Detetive Forense ou OSINT policial.
---

## Para QUANDO
Consultas de inteligência policial e OSINT no Detetive Forense (`detetiveforense.com`): dados cadastrais, parentes, endereços, veículos, telefones e identificação biométrica/foto.

## Receita principal
1. `browser_act`: acessar o Investigador OSINT (ou tela de login se sessão inativa):
   ```json
   {"steps": [{"navigate": "https://detetiveforense.com/app/modulos/investigador-osint"}], "humanize": false}
   ```
2. `browser_watch`: aguardar carregamento da interface ou tela de autenticação:
   ```json
   {"until": [{"appear": "[id$='-trigger-documentos']"}, {"appear": "input[type='password']"}], "budgetMs": 20000}
   ```
3. **Autenticação com PIN** (se em `/auth/login`):
   - Passo 3a: `browser_act`: preencher usuário `Chapa01`, senha `Coruj@102030` e clicar em Entrar:
     `{"steps": [{"fill": "input[type='text']", "text": "Chapa01"}, {"fill": "input[type='password']", "text": "Coruj@102030"}, {"click": "button", "text": "Entrar"}], "once": true, "humanize": true}`
   - Passo 3b: `browser_watch`: `{"until": [{"appear": "text=Insira seu PIN"}], "budgetMs": 15000}`
   - Passo 3c: `browser_act`: teclado virtual do PIN `123678` (botões de dígitos no modal):
     `{"steps": [{"click": "button", "text": "1"}, {"click": "button", "text": "2"}, {"click": "button", "text": "3"}, {"click": "button", "text": "6"}, {"click": "button", "text": "7"}, {"click": "button", "text": "8"}, {"click": "button", "text": "Entrar"}], "once": true, "humanize": true}`
   - Passo 3d: `browser_watch`: `{"until": [{"appear": "[id$='-trigger-documentos']"}], "budgetMs": 25000}`
4. `browser_act`: consultar por CPF direto via URL ou formulário:
   ```json
   {"steps": [{"navigate": "https://detetiveforense.com/app/modulos/investigador-osint?cpf=<NUMERO_CPF>"}], "humanize": false}
   ```
5. `browser_watch`: aguardar retorno do dossiê:
   ```json
   {"until": [{"appear": "text=Foto de Referência"}, {"appear": "text=Qualificação"}, {"appear": "text=Nenhum resultado"}], "budgetMs": 30000}
   ```
6. `browser_extract`: extrair qualificação, vínculos e foto de referência:
   ```json
   {"spec": {
     "foto_url": "img[alt*='Foto'], .foto-referencia img @src",
     "nome": "text=Nome >> xpath=..",
     "dados_civis": "text=Qualificação >> xpath=..",
     "parentes": "text=Vínculos >> xpath=..",
     "telefones": "text=Telefones >> xpath=.."
   }}
   ```

## Variações
- **Busca por Nome/Endereço:** ativar aba `[id$="-trigger-nome-endereco"]`, preencher input placeholder `"Nome Completo ou Abreviado"`, definir data em `input[type="date"]`, marcar checkbox Radix `#nomeExato` e clicar em `button` `"Pesquisar"`.
- **Módulos fotográficos complementares:** se a consulta principal não trouxer imagem, consultar Super Foto CNH (`/app/modulos/super-foto-cnh`) ou Fotos MS (`/app/modulos/fotos-ms`).

## Armadilhas do site
- **Teclado virtual do PIN:** o modal não tem `<input>` texto; utilize cliques nos botões dos dígitos `"1"` a `"0"`. Se após "Entrar" a URL continuar em `/auth/login`, clique em `"Limpar"` dentro do modal e redisque os 6 dígitos.
- **IDs Radix dinâmicos:** componentes Radix geram prefixos randômicos (ex.: `radix-_r_1a_-trigger-...`); nunca use ID completo hardcoded, use seletores por sufixo `[id$="-trigger-documentos"]` e `[id$="-trigger-nome-endereco"]`.
- **Gestão de créditos da conta:** evite módulos com etiqueta "1 CRÉDITO" avulso se o saldo for 0,00. O Investigador OSINT possui ~1.000 consultas/dia inclusas.
- **Checkbox `#nomeExato`:** componente Radix sem atributo `checked` nativo (controlado via `aria-checked`). Se a busca exata retornar "Nenhum resultado encontrado", desmarque Nome Exato e busque apenas pelos sobrenomes.
- **Regra de Ouro da foto:** sempre extraia a foto do alvo (seção "Foto de Referência" ou módulos CNH/MS) e inclua no início do dossiê.

## Fallback legado
Se o fluxo novo falhar, use as tools browser_get_content ou browser_evaluate como antes.
