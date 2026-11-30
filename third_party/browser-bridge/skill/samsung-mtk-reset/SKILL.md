---
name: samsung-mtk-reset
description: >
  Reset de fábrica e remoção de conta Samsung em aparelhos Samsung MediaTek (Helio G99 /
  MT6789, ex.: Galaxy A07 SM-A075M/DS) via ADB + recovery, com avaliação de Knox Guard
  (knox.kg.state) antes do wipe. Use quando o usuário pedir para formatar/resetar celular
  Samsung, remover conta Samsung sem senha, checar Knox Guard, ou discutir desbloqueio
  MTK (mtkclient, DA assinado, protocolo V6). Contém o caminho que FUNCIONOU e as pedras.
---

# Reset de Samsung MediaTek (Helio G99) — playbook testado

Aparelho de referência: **Galaxy A07, `SM-A075M/DS`, codinome `a07ub`, MT6789 (Helio G99), UFS,
Android 15 One UI**, serial de exemplo `R9XL3032JGJ`. Cenário: sem conta Google, conta Samsung de
terceiro sem senha, Knox Guard matriculado. Fluxo validado ponta a ponta em **18/09/2026**:
wipe limpo, setup "Hi there", sem conta Samsung, sem FRP, KG permaneceu livre.

## Regras de ouro

1. **Sem conta Google no aparelho = sem FRP.** A conta Samsung só prende se o
   *Reactivation Lock* (opt-in do dono) estiver ativo.
2. **Antes de qualquer wipe, checar Knox Guard** (seção abaixo). `Completed` = livre para
   formatar; lock ativo/financiamento = NÃO formatar (re-trava no primeiro boot com rede).
3. O recovery do Samsung **não pede a senha da tela** — o wipe é sempre acessível.
4. **mtkclient padrão NÃO funciona no MT6789** (protocolo V6, bootrom patchado) — não insistir.

## Diagnóstico via ADB

- ADB neste PC: `C:\Android\platform-tools\adb.exe`. O aparelho só aparece com USB debugging ON
  (Samsung: VID `04E8`, PID `6860`, interface "ADB Interface").
- `adb devices -l` — `device` = autorizado; `unauthorized` = aceitar o RSA na tela do aparelho.
- Contas registradas: `adb shell dumpsys account` — filtrar `type=com.osp` e
  `type=com.samsung.android.coreapps` **no lado do PC** (PowerShell Select-String).
- Knox Guard: `adb shell getprop knox.kg.state` e `adb shell getprop ro.boot.kg.bit`.
- Admins: `adb shell dumpsys device_policy` — `com.samsung.android.kgclient` como
  "Enabled Device Admins" significa matriculado (comum em usado/financiado no Brasil),
  mas quem manda é o estado (prop acima).

## Caminho validado

1. Remover o Samsung Experience Service (funciona, não é protegido):
   `adb shell pm uninstall -k --user 0 com.samsung.android.mobileservice` → Success.
   A conta `com.samsung.android.coreapps` é eliminada sozinha ("Authenticator no longer exist").
2. O app da Conta Samsung (`com.osp.app.signin`) é **protegido**: `pm uninstall -k --user 0`,
   `pm uninstall --user 0` e `pm disable-user --user 0` falham todos com
   "Failed to ... package". Não perder tempo com variações.
3. Não há gatilho de wipe por shell sem root: `adb shell cmd account help` não existe (exit 255)
   e `/system/bin/recovery` não é acessível (`recovery: inaccessible or not found`, exit 127).
4. **`adb reboot recovery`** → no aparelho (touch funciona): *Wipe data/factory reset* →
   *Factory data reset* → *Reboot system now*.
5. Boot final: setup "Hi there", sem conta Samsung, sem Google. KG re-registra no estado em que
   estava (`Completed` = livre). Conta Samsung 100% removida.

## Knox Guard (com.samsung.android.kgclient)

- Presente em todo Samsung; admin habilitado ≠ travado. Ler `knox.kg.state`:
  - **Completed** → ciclo encerrado (parcelas quitadas/liberado). Reset seguro; volta livre.
  - **Ongoing / lock ativo** → aparelho de financiadora/operadora em dia de cobrança. Um wipe
    re-trava no primeiro boot com rede. Caminho real: liberação na financiadora, ou rota paga
    (UnlockTool/EFT) apagando o estado via BROM — nunca pelo recovery.
- `ro.boot.kg.bit = 0` → sem bits de lock no bootloader (bom sinal complementar).

## As pedras (cada uma custou uma tentativa)

- `findstr` passado dentro do `adb shell` roda no Android e não existe lá — filtrar sempre no PC.
  `grep.exe` também não vem no platform-tools do Windows.
- O tool de shell usa cmd.exe: `;` não encadeia comandos — usar `&`. E dois `adb shell` lançados
  em `&` concorrentes **intercalam saída**: um "Success" pode ser do comando errado. Sempre
  verificar o estado DEPOIS com um comando separado.
- A tool PowerShell 5.1 cospe lixo CLIXML no fim da saída — ignorar (filtrar com Out-String).
- Falha genérica de `pm uninstall`/`pm disable-user` em pacote Samsung = proteção de pacote, não
  problema de permissão. Não há como contornar sem root.
- `timeout /t` dentro do tool reclama de redirecionamento de entrada — desnecessário.
- KG ativo como device admin também é candidato a explicar bloqueios; não mexer nele.

## BROM/MTK no G99 (só se o ADB não for possível)

- MT6789: protocolo **V6**, bootrom patchado. mtkclient padrão não suporta (Hovatek thread-47057).
- `sallecta/mtkclient_mod` (Codeberg) fala V6, mas exige **DA assinado** via `--loader` e só
  funciona em aparelhos **unfused**. Samsung tem DAA/SLA ativados → sem solução pública genérica.
- Test point SM-A075F/M: egsmtool.com/testpoints/183 · ISP pinout UFS: mobilerdx (A075F).
- Ferramentas pagas que suportam o A075F/M: UnlockTool ("Erase FRP" sem test point via MTP),
  EFT Pro (Reset FRP, MTP E-FRP, Write Flash), Chimera (DA/Auth Samsung manuais).
- A075 é **UFS**, não eMMC — diferente do fluxo Unisoc do Redmi A5 (ver skill `xiaomi-unisoc-reset`).

## Troubleshooting rápido

| Sintoma | Causa provável | Ação |
|---|---|---|
| `adb devices` vazio | USB debugging off / cabo só de carga | ativar dev options; conferir VID_04E8 |
| `unauthorized` | RSA pendente | aceitar o prompt na tela do aparelho |
| `Failed to uninstall/disable com.osp.app.signin` | proteção de pacote Samsung | ir direto para `adb reboot recovery` |
| `recovery: inaccessible or not found` | binário não exposto nessa One UI | usar `adb reboot recovery` |
| KG "Ongoing" / bit ≠ 0 | financiamento ativo | não formatar; resolver com a financiadora |
| Setup pede conta Samsung anterior | Reactivation Lock ativo | rota BROM/paid para persistent, ou senha do dono |
