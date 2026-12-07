package skillvault

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVault_EncryptPersistResolveAndRedact(t *testing.T) {
	dir := t.TempDir()
	v := New(dir)

	if err := v.Set("erp-portal", 1, "usuario.teste"); err != nil {
		t.Fatalf("Set 1: %v", err)
	}
	if err := v.Set("erp-portal", 2, `S3nh@"Forte`); err != nil {
		t.Fatalf("Set 2: %v", err)
	}

	// O arquivo gravado não deve conter o segredo em texto claro.
	rawEnc, err := os.ReadFile(filepath.Join(dir, "vault.enc"))
	if err != nil {
		t.Fatalf("Read vault.enc: %v", err)
	}
	if strings.Contains(string(rawEnc), "usuario.teste") || strings.Contains(string(rawEnc), "Forte") {
		t.Fatalf("segredo apareceu em texto claro no vault.enc")
	}

	// Reabrir a partir do disco deve preservar os dados.
	v2 := New(dir)
	specs := map[string]map[int]SecretSpec{
		"erp-portal": {
			1: {ID: 1, Label: "Usuário", AllowedDomains: []string{"erp.empresa.com.br"}},
			2: {ID: 2, Label: "Senha", AllowedDomains: []string{"erp.empresa.com.br"}},
		},
	}

	// Domínio proibido deve bloquear.
	if _, _, err := v2.ResolveString(`{"text":"{{VAULT:erp-portal:2}}"}`, specs, "https://evil.com/phish", true); err == nil {
		t.Fatalf("esperava bloqueio para domínio não autorizado")
	}

	// Domínio autorizado deve resolver com escape JSON válido.
	resolved, used, err := v2.ResolveString(`{"user":"{{VAULT:erp-portal:1}}","pass":"{{VAULT:erp-portal:2}}"}`, specs, "https://app.erp.empresa.com.br/login", true)
	if err != nil {
		t.Fatalf("ResolveString autorizado falhou: %v", err)
	}
	if !strings.Contains(resolved, `S3nh@\"Forte`) {
		t.Fatalf("esperava JSON escapado corretamente, obteve: %s", resolved)
	}

	// Redact mascara os segredos em logs/saídas.
	out := Redact(`ok user=usuario.teste pass=S3nh@"Forte`, used)
	if strings.Contains(out, "usuario.teste") || strings.Contains(out, "Forte") {
		t.Fatalf("Redact falhou: %s", out)
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("esperava [REDACTED] em: %s", out)
	}
}

func TestNormalizeSkillContent(t *testing.T) {
	in := "Login com {{VAULT:1}} e senha {{SECRET_2}}, mantendo {{VAULT:outro:3}}"
	got := NormalizeSkillContent("erp-portal", in)
	want := "Login com {{VAULT:erp-portal:1}} e senha {{VAULT:erp-portal:2}}, mantendo {{VAULT:outro:3}}"
	if got != want {
		t.Fatalf("got=%q want=%q", got, want)
	}
}
