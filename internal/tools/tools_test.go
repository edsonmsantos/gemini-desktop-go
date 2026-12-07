package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinToolsAndPipeline(t *testing.T) {
	dir := t.TempDir()
	reg := NewRegistry()
	RegisterBuiltin(reg, dir)

	p := &Pipeline{
		Registry:     reg,
		Policy:       PolicyFull,
		SpillDir:     filepath.Join(dir, "spill"),
		MaxOutputLen: 8192,
	}

	// 1. write_file
	out, err := p.Run(context.Background(), "c1", "write_file", `{"path":"sub/hello.txt","content":"linha 1\nlinha 2\nlinha 3"}`)
	if err != nil || !strings.Contains(out, "Arquivo gravado") {
		t.Fatalf("write_file falhou: err=%v out=%q", err, out)
	}

	// 2. edit_file
	out, err = p.Run(context.Background(), "c2", "edit_file", `{"path":"sub/hello.txt","old_text":"linha 2","new_text":"linha DOIS"}`)
	if err != nil || !strings.Contains(out, "Edição aplicada") {
		t.Fatalf("edit_file falhou: err=%v out=%q", err, out)
	}

	// 3. read_file
	out, err = p.Run(context.Background(), "c3", "read_file", `{"path":"sub/hello.txt"}`)
	if err != nil || !strings.Contains(out, "linha DOIS") {
		t.Fatalf("read_file falhou: err=%v out=%q", err, out)
	}

	// 4. grep_search
	out, err = p.Run(context.Background(), "c4", "grep_search", `{"pattern":"DOIS"}`)
	if err != nil || !strings.Contains(out, "sub/hello.txt:2:") {
		t.Fatalf("grep_search falhou: err=%v out=%q", err, out)
	}

	// 5. PolicyAsk exige aprovação para edição
	asked := false
	pAsk := &Pipeline{
		Registry: reg,
		Policy:   PolicyAsk,
		Approve: func(ctx context.Context, callID string, tool Tool, rawArgs map[string]any) (bool, error) {
			asked = true
			return false, nil
		},
	}
	if _, err := pAsk.Run(context.Background(), "c5", "write_file", `{"path":"x.txt","content":"a"}`); err == nil || !asked {
		t.Fatalf("esperava pedido de aprovação e negação, asked=%v err=%v", asked, err)
	}

	// 6. Spill de saída gigante
	big := strings.Repeat("A", 12000)
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = p.Run(context.Background(), "c6", "read_file", `{"path":"big.txt"}`)
	if err != nil || !strings.Contains(out, "Saída truncada") || !strings.Contains(out, "spill") {
		t.Fatalf("esperava spill da saída gigante, obteve len=%d err=%v", len(out), err)
	}
}

func TestPipelineFullPolicyWorkspaceConfinement(t *testing.T) {
	ws := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "fora.txt")

	reg := NewRegistry()
	RegisterBuiltin(reg, ws)

	var askedPaths []string
	p := &Pipeline{
		Registry:      reg,
		Policy:        PolicyFull,
		WorkspaceRoot: ws,
		Approve: func(ctx context.Context, callID string, tool Tool, rawArgs map[string]any) (bool, error) {
			if pstr, _ := rawArgs["path"].(string); pstr != "" {
				askedPaths = append(askedPaths, pstr)
			}
			return false, nil
		},
	}

	// Dentro do workspace não deve pedir aprovação em PolicyFull.
	if _, err := p.Run(context.Background(), "c_in", "write_file", `{"path":"dentro.txt","content":"ok"}`); err != nil {
		t.Fatalf("write_file dentro do workspace falhou: %v", err)
	}
	if len(askedPaths) != 0 {
		t.Fatalf("não esperava pedido de aprovação dentro do workspace, obteve %v", askedPaths)
	}

	// Fora do workspace (absoluto ou ../) deve exigir aprovação mesmo em PolicyFull.
	if _, err := p.Run(context.Background(), "c_out1", "write_file", `{"path":"../escape.txt","content":"x"}`); err == nil {
		t.Fatal("esperava negação para ../escape.txt fora do workspace")
	}
	if _, err := p.Run(context.Background(), "c_out2", "write_file", `{"path":"`+filepath.ToSlash(outsideFile)+`","content":"x"}`); err == nil {
		t.Fatal("esperava negação para caminho absoluto fora do workspace")
	}
	if len(askedPaths) != 2 {
		t.Fatalf("esperava 2 pedidos de aprovação para caminhos fora do workspace, obteve %v", askedPaths)
	}
}

func TestWebFetch_BlocksSSRF(t *testing.T) {
	dir := t.TempDir()
	reg := NewRegistry()
	RegisterBuiltin(reg, dir)

	p := &Pipeline{
		Registry:      reg,
		Policy:        PolicyTotal,
		WorkspaceRoot: dir,
	}

	blocked := []string{
		"http://127.0.0.1:8080/secret",
		"http://localhost:3000/",
		"http://169.254.169.254/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://10.0.0.1/",
		"http://192.168.1.10/",
		"http://100.100.100.200/latest/",
		"http://[::1]:8080/",
		"file:///etc/passwd",
	}
	for _, u := range blocked {
		_, err := p.Run(context.Background(), "ssrf", "web_fetch", `{"url":"`+u+`"}`)
		if err == nil {
			t.Fatalf("esperava bloqueio anti-SSRF para %s", u)
		}
	}
}
