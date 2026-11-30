package policymgr

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edsonmsantos/browser-bridge/crxsign"
)

func TestPolicy_GoldenJSON(t *testing.T) {
	id := crxsign.ExtensionID()
	updateURL := "http://127.0.0.1:9223/update"

	policyJSON := BuildExtensionSettingsJSON(id, updateURL)

	var parsed map[string]struct {
		InstallationMode  string `json:"installation_mode"`
		UpdateURL         string `json:"update_url"`
		OverrideUpdateURL bool   `json:"override_update_url"`
	}

	if err := json.Unmarshal([]byte(policyJSON), &parsed); err != nil {
		t.Fatalf("falha ao parsear JSON gerado da política: %v", err)
	}

	entry, ok := parsed[id]
	if !ok {
		t.Fatalf("ID %q ausente no JSON da política: %s", id, policyJSON)
	}
	if entry.InstallationMode != "normal_installed" {
		t.Errorf("installation_mode = %q, esperado 'normal_installed'", entry.InstallationMode)
	}
	if entry.UpdateURL != updateURL {
		t.Errorf("update_url = %q, esperado %q", entry.UpdateURL, updateURL)
	}
	if !entry.OverrideUpdateURL {
		t.Errorf("override_update_url = false, esperado true")
	}
}

func TestPolicy_TargetsByOS(t *testing.T) {
	linuxTargets := GetPolicyTargets("linux", "all")
	if len(linuxTargets) < 4 {
		t.Fatalf("esperava ao menos 4 navegadores no Linux para 'all', obteve %d", len(linuxTargets))
	}
	braveFound := false
	for _, target := range linuxTargets {
		if target.Browser == "brave" {
			braveFound = true
			if !strings.Contains(target.ConfigPath, "/etc/brave/policies/managed") {
				t.Errorf("caminho de política do Brave no Linux incorreto: %s", target.ConfigPath)
			}
		}
	}
	if !braveFound {
		t.Fatal("Brave não encontrado nos targets Linux")
	}

	winTargets := GetPolicyTargets("windows", "all")
	for _, target := range winTargets {
		if target.Browser == "brave" {
			if !strings.Contains(target.RegistryKey, `BraveSoftware\Brave`) {
				t.Errorf("chave do registry do Brave no Windows incorreta: %s", target.RegistryKey)
			}
		}
	}
}

func TestPolicy_FakeWriter_InstallAndRemove(t *testing.T) {
	memStore := make(map[string]string)
	fakeWriter := &FakePolicyWriter{Store: memStore}

	id := crxsign.ExtensionID()
	updateURL := "https://example.com/crx/update"

	opts := InstallOptions{
		Browser:   "brave",
		UpdateURL: updateURL,
		OS:        "linux",
		Writer:    fakeWriter,
	}

	err := ApplyPolicy(opts, id)
	if err != nil {
		t.Fatalf("ApplyPolicy falhou: %v", err)
	}

	path := "/etc/brave/policies/managed/browser_bridge.json"
	val, ok := memStore[path]
	if !ok {
		t.Fatalf("arquivo de política %s não foi gravado no FakeWriter", path)
	}
	if !strings.Contains(val, id) || !strings.Contains(val, updateURL) {
		t.Fatalf("conteúdo gravado incorreto: %s", val)
	}

	// Remove policy
	opts.Remove = true
	err = ApplyPolicy(opts, id)
	if err != nil {
		t.Fatalf("ApplyPolicy com remove falhou: %v", err)
	}
	if _, ok := memStore[path]; ok {
		t.Fatalf("arquivo %s deveria ter sido removido", path)
	}
}

func TestPolicy_ManagedFileWrapping(t *testing.T) {
	inner := BuildExtensionSettingsJSON(crxsign.ExtensionID(), "http://127.0.0.1:9223/update")
	wrapped := WrapManagedPolicyFile(inner)

	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(wrapped), &top); err != nil {
		t.Fatalf("arquivo gerenciado não é JSON válido: %v", err)
	}
	raw, ok := top["ExtensionSettings"]
	if !ok {
		t.Fatalf("arquivo gerenciado sem a chave ExtensionSettings: %s", wrapped)
	}
	var innerParsed map[string]struct {
		InstallationMode  string `json:"installation_mode"`
		UpdateURL         string `json:"update_url"`
		OverrideUpdateURL bool   `json:"override_update_url"`
	}
	if err := json.Unmarshal(raw, &innerParsed); err != nil {
		t.Fatalf("inner inválido: %v", err)
	}
	e, ok := innerParsed[crxsign.ExtensionID()]
	if !ok {
		t.Fatalf("ID fixo ausente no inner: %s", string(raw))
	}
	if e.InstallationMode != "normal_installed" || !e.OverrideUpdateURL {
		t.Fatalf("campos inesperados: %+v", e)
	}
}
