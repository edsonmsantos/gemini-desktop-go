// Package bridgeext embute os arquivos da extensão do navegador e os registra
// no extensionpack da biblioteca browser-bridge. //go:embed não cruza módulos,
// então o binário do app precisa da própria cópia (mantenha em sincronia com
// browser-bridge/extension).
package bridgeext

import (
	"embed"
	"io/fs"

	"github.com/edsonmsantos/browser-bridge/extensionpack"
)

//go:embed all:extension
var embedded embed.FS

func init() {
	if sub, err := fs.Sub(embedded, "extension"); err == nil {
		extensionpack.SetFS(sub)
	}
}
