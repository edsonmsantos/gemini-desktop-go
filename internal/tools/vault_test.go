package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"geminidesktop-go/internal/skillvault"
)

func TestVault_ReadSkillNormalizesAndPipelineRedacts(t *testing.T) {
	tmp := t.TempDir()
	skillDir := filepath.Join(tmp, "erp-portal")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillMD := "---\nname: ERP Portal\ndescription: Login ERP\nsecrets:\n  - id: 1\n    label: API Key\n    type: password\n    required: true\n---\nUse {{VAULT:1}} no comando.\n"
	skillPath := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillPath, []byte(skillMD), 0o644); err != nil {
		t.Fatal(err)
	}

	vault := skillvault.New(filepath.Join(tmp, "vault"))
	if err := vault.Set("erp-portal", 1, "segredo-super-123"); err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry()
	RegisterBuiltin(reg, tmp)

	pipe := &Pipeline{
		Registry:      reg,
		Policy:        PolicyTotal,
		WorkspaceRoot: tmp,
		ResolveVault: func(_ context.Context, _ string, rawArgs json.RawMessage) (json.RawMessage, func(string) string, error) {
			resolved, used, err := vault.ResolveString(string(rawArgs), nil, "", true)
			if err != nil {
				return nil, nil, err
			}
			return json.RawMessage(resolved), func(s string) string {
				return skillvault.Redact(s, used)
			}, nil
		},
	}

	// 1. read_file no SKILL.md normaliza {{VAULT:1}} sem revelar o segredo
	readOut, err := pipe.Run(context.Background(), "c1", "read_file", `{"path":"`+skillPath+`"}`)
	if err != nil {
		t.Fatalf("read_file falhou: %v", err)
	}
	if strings.Contains(readOut, "segredo-super-123") {
		t.Fatalf("read_file vazou o segredo!")
	}
	if !strings.Contains(readOut, "{{VAULT:erp-portal:1}}") {
		t.Fatalf("esperava placeholder qualificado em read_file, obteve:\n%s", readOut)
	}

	// 2. run_command recebe o valor real em tempo de execução, mas stdout sai mascarado
	cmdOut, err := pipe.Run(context.Background(), "c2", "run_command", `{"command":"printf 'val=%s' '{{VAULT:erp-portal:1}}'"}`)
	if err != nil {
		t.Fatalf("run_command falhou: %v", err)
	}
	if strings.Contains(cmdOut, "segredo-super-123") {
		t.Fatalf("run_command vazou o segredo na saída: %s", cmdOut)
	}
	if !strings.Contains(cmdOut, "val=[REDACTED]") {
		t.Fatalf("esperava val=[REDACTED], obteve: %s", cmdOut)
	}
}
