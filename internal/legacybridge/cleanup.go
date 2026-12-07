// Package legacybridge remove resíduos de versões antigas do browser-bridge
// que rodavam como binário avulso (fora do aplicativo).
//
// Por que isso existe: antes, o bridge podia ser instalado à mão em
// ~/.local/bin/browser-bridge e registrado em configs de agentes (ex.: o
// mcp_config.json do agy). Esse binário envelhece silenciosamente — ele não é
// atualizado quando o app é recompilado — e passa a expor schemas de ferramenta
// antigos. Em modelos Gemini isso derruba o turno inteiro com
// INVALID_ARGUMENT ao declarar, por exemplo, `type: "array"` sem `items`.
//
// A limpeza roda na inicialização: encerra qualquer processo do binário legado
// e apaga o arquivo. Depois disso, a única fonte do bridge é o subcomando
// `mcp-bridge` do próprio executável.
package legacybridge

import (
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// LegacyName é o nome do binário avulso que deixou de ser suportado.
const LegacyName = "browser-bridge"

// candidatePaths devolve os caminhos onde a instalação avulsa costuma ficar.
func candidatePaths() []string {
	var paths []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths,
			filepath.Join(home, ".local", "bin", LegacyName),
			filepath.Join(home, "bin", LegacyName),
		)
	}
	if exe, err := os.Executable(); err == nil {
		// Instalações antigas também ficavam ao lado do binário do app.
		dir := filepath.Dir(exe)
		paths = append(paths, filepath.Join(dir, LegacyName))
	}
	return paths
}

// isLegacyBinary confirma que o arquivo é o binário avulso, e não o próprio
// executável do app (que pode se chamar browser-bridge em builds antigos).
func isLegacyBinary(path string) bool {
	if path == "" {
		return false
	}
	self, err := os.Executable()
	if err == nil {
		if same, statErr := sameFile(self, path); statErr == nil && same {
			return false
		}
	}
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return false
	}
	return true
}

// Cleanup encerra processos do binário avulso e remove os arquivos.
// Nunca interrompe a inicialização: falhas apenas são registradas.
func Cleanup() {
	paths := candidatePaths()
	var removed int
	for _, p := range paths {
		if !isLegacyBinary(p) {
			continue
		}
		// Encerra antes de apagar: um processo em execução recria arquivos e
		// mantém o binário aberto em alguns sistemas.
		if n := killProcessesByName(p); n > 0 {
			log.Printf("[bridge] encerrados %d processo(s) do binário legado %s", n, p)
		}
		if err := os.Remove(p); err != nil {
			if !os.IsNotExist(err) {
				log.Printf("[bridge] não foi possível remover %s: %v", p, err)
			}
			continue
		}
		removed++
		log.Printf("[bridge] binário legado removido: %s", p)
	}
	_ = removed
}

// hasLegacyPath informa se o caminho aponta para uma instalação avulsa.
//
// Normaliza separadores: caminhos Windows (`C:\...\browser-bridge.exe`) não são
// entendidos por filepath.Base no Linux, e a checagem precisa ser consistente.
func hasLegacyPath(cmd string) bool {
	c := strings.TrimSpace(cmd)
	if c == "" {
		return false
	}
	c = strings.ReplaceAll(c, `\`, "/")
	base := strings.ToLower(path.Base(c))
	base = strings.TrimSuffix(base, ".exe")
	return base == LegacyName
}
