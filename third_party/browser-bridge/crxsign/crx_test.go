package crxsign_test

import (
	"crypto/rand"
	"crypto/rsa"
	"testing"

	"github.com/edsonmsantos/browser-bridge/crxsign"
)

func TestExtensionID(t *testing.T) {
	expectedID := "jdmlnlfgfkhlpfemlbokahlichlbefkc"
	id := crxsign.ExtensionID()
	if id != expectedID {
		t.Fatalf("ExtensionID() = %q, esperado %q", id, expectedID)
	}
	if len(id) != 32 {
		t.Fatalf("ExtensionID() length = %d, esperado 32", len(id))
	}
	for i, c := range id {
		if c < 'a' || c > 'p' {
			t.Fatalf("ExtensionID()[%d] = %c, fora do alfabeto a-p", i, c)
		}
	}
}

func TestKeys_ParseAndMatch(t *testing.T) {
	priv, err := crxsign.DefaultPrivateKey()
	if err != nil {
		t.Fatalf("falha ao carregar chave privada padrão: %v", err)
	}
	pub, err := crxsign.DefaultPublicKey()
	if err != nil {
		t.Fatalf("falha ao carregar chave pública padrão: %v", err)
	}
	if priv.PublicKey.N.Cmp(pub.N) != 0 || priv.PublicKey.E != pub.E {
		t.Fatal("chave pública não corresponde à chave privada padrão")
	}
}

func TestCRX3_PackAndVerify(t *testing.T) {
	priv, err := crxsign.DefaultPrivateKey()
	if err != nil {
		t.Fatalf("falha ao obter chave privada: %v", err)
	}
	pub, err := crxsign.DefaultPublicKey()
	if err != nil {
		t.Fatalf("falha ao obter chave pública: %v", err)
	}

	files := map[string][]byte{
		"manifest.json": []byte(`{"manifest_version":3,"name":"Test","version":"0.4.0"}`),
		"background.js": []byte(`console.log("hello test");`),
	}

	crxBytes, err := crxsign.PackCRX(files, priv)
	if err != nil {
		t.Fatalf("PackCRX falhou: %v", err)
	}

	if len(crxBytes) < 16 {
		t.Fatalf("CRX gerado muito curto: %d bytes", len(crxBytes))
	}

	if string(crxBytes[:4]) != "Cr24" {
		t.Fatalf("Magic inválido: %q", string(crxBytes[:4]))
	}

	// Verifica CRX com a chave pública
	if err := crxsign.VerifyCRX(crxBytes, pub); err != nil {
		t.Fatalf("VerifyCRX falhou: %v", err)
	}

	// Verifica rejeição com chave pública diferente
	diffKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("falha gerando diffKey: %v", err)
	}
	if err := crxsign.VerifyCRX(crxBytes, &diffKey.PublicKey); err == nil {
		t.Fatal("VerifyCRX deveria falhar com chave pública diferente")
	}

	// alterando os bytes do payload deve falhar
	corrupted := make([]byte, len(crxBytes))
	copy(corrupted, crxBytes)
	corrupted[len(corrupted)-1] ^= 0xFF
	if err := crxsign.VerifyCRX(corrupted, pub); err == nil {
		t.Fatal("VerifyCRX deveria falhar com arquivo corrompido")
	}
}

func TestUpdateXML(t *testing.T) {
	xml := crxsign.GenerateUpdateXML("jdmlnlfgfkhlpfemlbokahlichlbefkc", "https://example.com/downloads", "0.4.0")
	expected := `<gupdate xmlns="http://www.google.com/update2/response" protocol="2.0"><app appid="jdmlnlfgfkhlpfemlbokahlichlbefkc"><updatecheck codebase="https://example.com/downloads/ext.crx" version="0.4.0" status="ok"/></app></gupdate>`
	if xml != expected {
		t.Fatalf("GenerateUpdateXML inesperado:\nobtido:   %s\nesperado: %s", xml, expected)
	}
}
