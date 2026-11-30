---
name: xiaomi-unisoc-reset
description: >
  Reset de fábrica / destravamento de Xiaomi Unisoc (Redmi A5 "serenity", A3x, Poco C71 —
  chip UMS9230E, eMMC) via BROM com spd_dump, quando senha e contas foram esquecidas.
  Use quando o usuário mencionar destravar/formatar celular Xiaomi/Unisoc/Spreadtrum
  travado, modo download, BROM, spd_dump, FDL, ou continuar o trabalho do kit em
  Downloads\redmi-a5-kit. Contém o caminho que FUNCIONOU e todas as pedras do caminho.
---

# Reset de Xiaomi Unisoc (UMS9230E) via BROM — playbook testado

Aparelho de referência: **Redmi A5, codinome `serenity`, UMS9230E, eMMC 5.1, Android 15
(HyperOS A15.0.31.0.VGWMIXM)** — travado por senha, sem contas conhecidas.
Fluxo validado ponta a ponta em 15/09/2026: aparelho voltou ao setup de fábrica ("Hi there").

> Aparelhos **Samsung/MediaTek** (Helio G99, Knox Guard, conta Samsung) → ver skill
> `samsung-mtk-reset` (fluxo ADB + recovery validado; mtkclient não serve para MT6789).

## Kit (Downloads\redmi-a5-kit)

- `ums9230e_Tecno_KL4\` — **O PACOTE CERTO** (baixar do release 1.72 de
  `TomKing062/CVE-2022-38694_unlock_bootloader`). Contém: `spd_dump.exe` (branch:main,
  sha1 fa0becf5…), `fdl1-dl.bin` (59.528 B), `fdl2-dl.bin` (1.620.120 B),
  `custom_exec_no_verify_65015f08.bin` (96 B — blob do exploit CVE-2022-38694),
  `misc-wipe.bin` (2 KB).
- `flash\` — pasta de trabalho antiga (FDLs errados; não usar mais).
- `ums9230_emmc\`, `spd_dump\` — pacotes universais da **variante errada do chip**
  (fdl2 universal NACKa tudo com 0x00fe; fdl1-dl universal CRASHA o bootrom no exec).
- `serenity_global-images-A15.0.31.0.VGWMIXM_15.0\images\` — firmware oficial: contém
  `fdl1-sign.bin`, `lk-fdl2-sign.bin` (assinados Xiaomi, wrapper DHTB), XML de projeto
  ResearchDownload, `userdata.img` vazio.
- `SPD_Research_Tool\` — ResearchDownload R25.20 (2020): **rejeita DHTB**
  ("bin packet version is not support", erro 10003) e trava no XML completo
  (heap corruption). Só o XML mínimo (`minimal_flash.xml`) carrega, mas não ajuda.

## Caminho dourado (o que funcionou)

1. Aparelho: bateria ≥30%, desligado por completo (cabo desconectado;
   `Power + Vol+` ~10s força o desligamento — com cabo conectado ele religa sozinho).
2. Disparar ANTES do usuário conectar (a tool espera pela porta):
   ```
   cd Downloads\redmi-a5-kit\ums9230e_Tecno_KL4
   spd_dump.exe --wait 300 exec_addr 0x65015f08 fdl fdl1-dl.bin 0x65000800 fdl fdl2-dl.bin 0x9efffe00 exec <COMANDOS> reset
   ```
   Em script: `cmd /c "... < NUL"` (NUL evita o pause "Pressione qualquer tecla"
   travar o pipe).
3. Usuário conecta segurando **só o Volume−** (~10s). Tela fica preta — normal.
   Se aparecer fastboot/logo, a janela do BROM se perdeu: repita.
4. Handshake saudável: `CHECK_BAUD bootrom` → `BSL_REP_VER: "SPRD3\0"` → exec do blob
   → FDL1 ("Spreadtrum Boot Block version 1.1") → FDL2 → tabela lida (81 partições).
5. Reset de fábrica (o truque que fecha o caso):
   ```
   exec partition_list partition.xml p e userdata e metadata reset
   ```
   **`e userdata` NÃO apaga a partição** — é uma macro que grava o BCB
   `boot-recovery` na misc + apaga persist (FRP). O wipe real acontece no
   **recovery do próprio aparelho** no boot seguinte. NÃO rodar `e misc` depois
   (apaga o BCB e cancela o wipe). `e metadata` limpa as chaves FBE.
6. No boot: recovery formata (erros `logwrapper`/`/metadata/ota` são benignos —
   metadata já estava apagada) → reinicia no setup de fábrica, sem senha.

## As pedras (cada uma custou uma tentativa)

- **Pacote errado**: `ums9230` (sem E) ≠ `ums9230e`. O fdl1-dl universal crasha o
  bootrom no exec (sem mensagem — o aparelho só some do USB e fica zombie:
  enumera COM mas não responde, `usb_send failed (0/1)`).
- **FDLs oficiais Xiaomi (DHTB)**: bootrom aceita e executa, mas o `lk-fdl2` NACKa
  tudo com `0x00fe` (protocolo próprio da Xiaomi).spd_dump não fala esse protocolo;
  ResearchDownload não digere DHTB. beco sem saída — não insistir.
- **Porta zombie**: após qualquer falha pós-exec, o aparelho fica meio-vivo no USB.
  Sempre `Power+Vol+` (cabo fora) antes da próxima tentativa. Checar
  `Get-PnpDevice | ? InstanceId -match 'VID_1782'`.
- **Processos órfãos**: `kill_shell` pode não matar a árvore (powershell → cmd →
  spd_dump). Um spd_dump órfão segura a porta e come as janelas seguintes.
  `taskkill /PID <powershell_pid> /T /F`.
- **Janela do BROM**: curta (~dezenas de segundos). `--wait 300` na tool resolve a
  corrida; disparar o script ANTES do usuário conectar.
- **stdin**: pipes com `echo` consomem confirmações; prompts "Answer y" (leitura/
  erase de userdata) com EOF são pulados silenciosamente. `< NUL` para o pause.
- **Slot A/B**: loops de boot fazem fallback para o **slot a** (imagens stale →
  "device is corrupt" vermelho + poweroff). Corrigir com `set_active b` + zerar misc
  (`w misc misc_zeros.bin`, arquivo de 2 KB de zeros).
- **`e userdata` pede confirmação "y"** no modo interativo; em one-line mode executa
  como macro (ver caminho dourado).
- **`set_active` faz read-modify-write de 16 MB** na região da misc (normal, sem
  perda — o log assusta: "read/write 0x1000000").
- **Persist apagada deixa aviso AVB** "device is corrupt" no boot — cosmético; para
  eliminá-lo de verdade seria necessário persist original (não existe backup) ou
  unlock do bootloader (patched splloader → risco de brick, recuperável regravando o
  spl original — ver issue #309 do repo).

## Comandos spd_dump úteis (runtime, após `exec`)

- `partition_list FILE` / `p` — tabela GPT (81 partições; userdata = 110473 MB)
- `read_part <part> <offset> <size> FILE` — dump (persist/misc/miscdata…)
- `w <part> FILE` — escrever arquivo na partição
- `e|erase_part <part>` — apagar partição (persist/misc pequenas OK; userdata = macro BCB)
- `wov <part> <offset> <valor>` — escrever valor pontual
- `set_active {a,b}` — trocar slot ativo
- `check_part <part>` / `part_size <part>` — sanidade
- `verity {0,1}` — dm-verity
- `reset` / `reboot-recovery` / `reboot-fastboot` — saídas
- Diagnóstico de estado: `read_part miscdata 8192 64 m.bin` (estado de lock Xiaomi:
  64 zeros = locked; 32 string + 16 hash + 16 hash = unlocked); offset 0 = info do eMMC.

## Troubleshooting rápido

| Sintoma | Causa provável | Ação |
|---|---|---|
| `usb_send failed` imediato | aparelho zombie | força off, repete janela |
| `CHECK_BAUD FAIL` pós-FDL1 | fdl1 errado (pack universal) | usar pack KL4 |
| Tabela NACK 0x00fe | fdl2 Xiaomi (lk) | usar fdl2-dl do KL4 |
| Loop logo + "device is corrupt" | slot a / persist zerada | `set_active b` + zerar misc; se persistir, unlock |
| Volta sempre ao recovery | BCB na misc | `w misc misc_zeros.bin` |
| Tool não enxerga porta ao conectar | janela BROM expirou antes do exec | manter `--wait 300` e disparar antes |
