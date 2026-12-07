package llm

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestSanitizeToolSchema_ArrayWithoutItemsGetsDefaultItems(t *testing.T) {
	// Caso real reportado (MCP sicap/cadastrar_pessoa): array sem `items` causava
	// INVALID_ARGUMENT (code 400) no Gemini GenerateContentRequest.
	raw := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"nome": map[string]any{"type": "string"},
			"enderecos": map[string]any{
				"type":        "array",
				"description": `Lista de endereços. Ex: {"endereco": "Rua X"}`,
			},
			"tags": map[string]any{
				"type":  "array",
				"items": map[string]any{},
			},
		},
		"required": []any{"nome", "campo_inexistente"},
	}

	got := SanitizeToolSchema(raw)

	// Não deve mutar o mapa original.
	origEnderecos := raw["properties"].(map[string]any)["enderecos"].(map[string]any)
	if _, exists := origEnderecos["items"]; exists {
		t.Fatal("SanitizeToolSchema não pode mutar o mapa original")
	}

	props := got["properties"].(map[string]any)
	for _, field := range []string{"enderecos", "tags"} {
		prop := props[field].(map[string]any)
		items, ok := prop["items"].(map[string]any)
		if !ok || items["type"] != "string" {
			t.Fatalf("propriedade %s esperava items.type=string, obteve %#v", field, prop["items"])
		}
	}

	req := got["required"].([]string)
	if !reflect.DeepEqual(req, []string{"nome"}) {
		t.Fatalf("required deveria filtrar chaves ausentes: %#v", req)
	}
}

func TestSanitizeToolSchema_UnwrapsNullableAnyOfTypeListAndUnsupportedKeywords(t *testing.T) {
	raw := map[string]any{
		"$schema":              "https://json-schema.org/draft/2020-12/schema",
		"additionalProperties": false,
		"$defs": map[string]any{
			"Filter": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"values": map[string]any{"type": "array"},
				},
			},
		},
		"type": "object",
		"properties": map[string]any{
			"cwd": map[string]any{
				"anyOf": []any{
					map[string]any{"type": "string"},
					map[string]any{"type": "null"},
				},
				"description": "Diretório",
			},
			"tags": map[string]any{
				"anyOf": []any{
					map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					map[string]any{"type": "null"},
				},
			},
			"limit": map[string]any{
				"type":             []any{"integer", "null"},
				"exclusiveMinimum": 0,
			},
			"mode": map[string]any{
				"const": "fast",
			},
			"filters": map[string]any{
				"type":  "array",
				"items": map[string]any{"$ref": "#/$defs/Filter"},
			},
			"nested": map[string]any{
				"allOf": []any{
					map[string]any{"$ref": "#/$defs/Filter"},
				},
			},
		},
	}

	got := SanitizeToolSchema(raw)
	for _, forbidden := range []string{"$schema", "additionalProperties", "$defs"} {
		if _, exists := got[forbidden]; exists {
			t.Fatalf("chave %q deveria ter sido removida da raiz", forbidden)
		}
	}

	props := got["properties"].(map[string]any)

	cwd := props["cwd"].(map[string]any)
	if cwd["type"] != "string" || cwd["description"] != "Diretório" {
		t.Fatalf("cwd deveria desembrulhar para string: %#v", cwd)
	}
	if _, exists := cwd["anyOf"]; exists {
		t.Fatal("anyOf anulável deveria ser removido")
	}

	tags := props["tags"].(map[string]any)
	if tags["type"] != "array" {
		t.Fatalf("tags deveria desembrulhar para array: %#v", tags)
	}
	if items, _ := tags["items"].(map[string]any); items["type"] != "string" {
		t.Fatalf("tags.items inesperado: %#v", tags["items"])
	}

	limit := props["limit"].(map[string]any)
	if limit["type"] != "integer" {
		t.Fatalf("limit deveria normalizar lista de tipos: %#v", limit)
	}
	if _, exists := limit["exclusiveMinimum"]; exists {
		t.Fatal("exclusiveMinimum deveria ser removido")
	}

	mode := props["mode"].(map[string]any)
	if mode["type"] != "string" || len(mode["enum"].([]any)) != 1 || mode["enum"].([]any)[0] != "fast" {
		t.Fatalf("const deveria virar enum + type: %#v", mode)
	}

	filters := props["filters"].(map[string]any)
	fItems := filters["items"].(map[string]any)
	if _, exists := fItems["additionalProperties"]; exists {
		t.Fatal("additionalProperties dentro de $ref resolvido deveria ser removido")
	}
	fProps := fItems["properties"].(map[string]any)
	fVals := fProps["values"].(map[string]any)
	if vItems, _ := fVals["items"].(map[string]any); vItems["type"] != "string" {
		t.Fatalf("array dentro de $ref deveria receber items padrão: %#v", fVals)
	}

	nested := props["nested"].(map[string]any)
	if _, exists := nested["allOf"]; exists {
		t.Fatal("allOf deveria ser desembrulhado e removido")
	}
	if nProps, ok := nested["properties"].(map[string]any); !ok || nProps["values"] == nil {
		t.Fatalf("nested.properties deveria herdar do $ref em allOf: %#v", nested)
	}

	// Garante que tudo serializa em JSON válido sem ciclos.
	if _, err := json.Marshal(got); err != nil {
		t.Fatalf("json.Marshal falhou: %v", err)
	}
}
