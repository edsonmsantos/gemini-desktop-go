# systray (cópia local patchada)

Cópia de `fyne.io/systray v1.12.2` com **uma** correção local, referenciada pelo
`go.mod` do projeto via `replace fyne.io/systray => ./third_party/systray`.

## Patch aplicado

Arquivo: `systray_windows.go`, função `nativeStart`.

Problema: `RunWithExternalLoop` criava a janela Win32 da bandeja na thread do
chamador (`Register`), mas bombeava mensagens (`GetMessage`) em uma **goroutine
separada**. Como mensagens Win32 têm afinidade de thread, `WM_LBUTTONUP` e
`WM_RBUTTONUP` nunca chegavam ao `wndProc` — o ícone aparecia na bandeja mas
ignorava cliques.

Correção: a thread atual é travada com `runtime.LockOSThread()` e o loop de
mensagens é executado nela (síncrono), garantindo que criação da janela e
bombeamento ocorram na mesma thread.

```go
func nativeStart() {
	runtime.LockOSThread()
	nativeLoop()
}
```

## Atualização

Ao atualizar a lib, reaplique esta alteração em `nativeStart` (e confira se a
nota de import `runtime` foi mantida). Se upstream corrigir o problema, o
`replace` pode ser removido.
