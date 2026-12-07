package license

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// cacheFileNome é o arquivo onde o último recibo validado é persistido.
const cacheFileNome = "license.json"

// defaultCachePath devolve ~/.geminidesktop/license.json.
func defaultCachePath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".geminidesktop", cacheFileNome)
}

func (v *Verifier) resolvedCachePath() string {
	if v.opts.CachePath != "" {
		return v.opts.CachePath
	}
	return defaultCachePath()
}

// loadCache lê o recibo persistido. O conteúdo NUNCA é confiado sem que a
// assinatura tenha sido verificada em Verify.
func loadCache(path string) (Receipt, bool) {
	if path == "" {
		return Receipt{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Receipt{}, false
	}
	var receipt Receipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return Receipt{}, false
	}
	return receipt, true
}

// saveCache persiste o recibo verificado com permissões restritas.
func saveCache(path string, receipt Receipt) {
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func clearCache(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
}

// cacheValid indica se o recibo ainda cobre a janela offline.
func cacheValid(receipt Receipt, now time.Time) bool {
	return receipt.Licensed && receipt.ValidUntilTime().After(now)
}

// isLegacyReceipt marca recibos persistidos sem deviceId (emissão antiga).
func isLegacyReceipt(receipt Receipt) bool {
	return strings.TrimSpace(receipt.DeviceID) == ""
}
