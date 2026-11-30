package server

import (
	"strings"
	"testing"
)

func makeBlock(body string) string {
	return browserBridgeBegin + "\n" + body + "\n" + browserBridgeEnd
}

func TestUpsertMarkedBlock_AppendsWhenMissing(t *testing.T) {
	block := makeBlock("BODY")
	got := upsertMarkedBlock("user content", browserBridgeBegin, browserBridgeEnd, block)
	if !strings.Contains(got, "user content") {
		t.Fatalf("conteúdo do usuário perdido: %q", got)
	}
	if !strings.Contains(got, "BODY") {
		t.Fatalf("bloco não anexado: %q", got)
	}
	if strings.Count(got, browserBridgeBegin) != 1 {
		t.Fatalf("marcador duplicado: %q", got)
	}
	if !strings.HasSuffix(got, browserBridgeEnd+"\n") {
		t.Fatalf("bloco deve terminar com o marcador: %q", got)
	}
}

func TestUpsertMarkedBlock_Idempotent(t *testing.T) {
	block := makeBlock("BODY")
	first := upsertMarkedBlock("", browserBridgeBegin, browserBridgeEnd, block)
	second := upsertMarkedBlock(first, browserBridgeBegin, browserBridgeEnd, block)
	if first != second {
		t.Fatalf("não idempotente:\n1) %q\n2) %q", first, second)
	}
}

func TestUpsertMarkedBlock_ReplacesExisting(t *testing.T) {
	original := "antes\n" + makeBlock("VELHO") + "\ndepois"
	got := upsertMarkedBlock(original, browserBridgeBegin, browserBridgeEnd, makeBlock("NOVO"))
	if strings.Contains(got, "VELHO") {
		t.Fatalf("bloco antigo não substituído: %q", got)
	}
	if !strings.Contains(got, "antes") || !strings.Contains(got, "depois") || !strings.Contains(got, "NOVO") {
		t.Fatalf("preservação/atualização falhou: %q", got)
	}
}
