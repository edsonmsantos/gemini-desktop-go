package server

import "testing"

func TestParseGitStatus(t *testing.T) {
	out := " M internal/server/dev_files.go\n" +
		"?? novo-arquivo.txt\n" +
		"A  adicionado.go\n" +
		"D  removido.go\n" +
		"R  antigo.go -> novo-nome.go\n" +
		"!! ignorado.go\n" +
		"\n"

	files := parseGitStatus(out)
	if len(files) != 5 {
		t.Fatalf("esperava 5 arquivos, obteve %d: %+v", len(files), files)
	}

	want := map[string]string{
		"internal/server/dev_files.go": "M",
		"novo-arquivo.txt":             "??",
		"adicionado.go":                "A",
		"removido.go":                  "D",
		"novo-nome.go":                 "R",
	}
	for _, f := range files {
		ws, ok := want[f.Path]
		if !ok {
			t.Fatalf("caminho inesperado: %q (status %q)", f.Path, f.Status)
		}
		if f.Status != ws {
			t.Fatalf("status de %q: esperado %q, obteve %q", f.Path, ws, f.Status)
		}
	}
}

func TestFindEditorCommand(t *testing.T) {
	// Não falha se o VS Code não estiver instalado; só valida a assinatura.
	path, err := findEditorCommand()
	if err != nil {
		t.Skip("VS Code não disponível nesta máquina")
	}
	if path == "" {
		t.Fatal("caminho vazio sem erro")
	}
}
