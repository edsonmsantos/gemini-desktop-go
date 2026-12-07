package llm

import (
	"fmt"
	"strings"
)

// SanitizeToolSchema normaliza um JSON Schema de ferramenta (especialmente MCP)
// para o subconjunto aceito por Gemini (GenerateContentRequest), OpenAI e
// Anthropic, sem modificar o mapa original.
//
// Principais correções aplicadas recursivamente:
//   - Garante `items` em todo nó `type: "array"` (evita INVALID_ARGUMENT em
//     Gemini quando servidores MCP omitem `items`, ex.: propriedades lista).
//   - Desembrulha `anyOf` / `oneOf` com variante `{"type":"null"}` e arrays de
//     tipos como `["string","null"]` (comuns em Pydantic/FastMCP).
//   - Expande `$ref` locais (`#/$defs/...` ou `#/definitions/...`) e remove
//     palavras-chave rejeitadas por validadores estritos (`$schema`, `$id`,
//     `$defs`, `definitions`, `additionalProperties`, `exclusiveMinimum`, etc.).
//   - Filtra `required` para referenciar apenas chaves presentes em `properties`.
func SanitizeToolSchema(schema map[string]any) map[string]any {
	if len(schema) == 0 {
		return map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		}
	}

	cloned := cloneSchemaMap(schema)
	defs := extractLocalDefs(cloned)

	out := sanitizeSchemaNode(cloned, defs, 0)
	if out == nil {
		out = map[string]any{}
	}

	// Raiz de parâmetros de ferramenta precisa ser object com properties.
	if _, ok := out["type"]; !ok {
		out["type"] = "object"
	}
	if t, _ := out["type"].(string); t == "object" {
		if _, ok := out["properties"].(map[string]any); !ok {
			out["properties"] = map[string]any{}
		}
	}
	return out
}

func extractLocalDefs(root map[string]any) map[string]map[string]any {
	defs := map[string]map[string]any{}
	for _, key := range []string{"$defs", "definitions"} {
		if m, ok := root[key].(map[string]any); ok {
			for name, raw := range m {
				if sub, ok := raw.(map[string]any); ok {
					defs[name] = sub
				}
			}
		}
	}
	return defs
}

func sanitizeSchemaNode(node map[string]any, defs map[string]map[string]any, depth int) map[string]any {
	if node == nil || depth > 24 {
		return nil
	}

	// Resolve $ref local (#/$defs/Foo ou #/definitions/Foo) antes de limpar.
	if ref, ok := node["$ref"].(string); ok && ref != "" {
		if resolved := resolveLocalRef(ref, defs); resolved != nil {
			merged := cloneSchemaMap(resolved)
			for k, v := range node {
				if k == "$ref" {
					continue
				}
				merged[k] = v
			}
			node = merged
		}
	}

	// Remove metadados/restrições rejeitados pelo validador protobuf do Gemini.
	for _, unsupported := range []string{
		"$schema",
		"$id",
		"$comment",
		"$defs",
		"definitions",
		"$ref",
		"additionalProperties",
		"patternProperties",
		"unevaluatedProperties",
		"exclusiveMinimum",
		"exclusiveMaximum",
	} {
		delete(node, unsupported)
	}

	// Normaliza `type` quando vier como lista (ex.: ["string", "null"]).
	normalizeTypeField(node)

	// Converte `const` em `enum` unitário.
	if cVal, hasConst := node["const"]; hasConst {
		if _, hasEnum := node["enum"]; !hasEnum {
			node["enum"] = []any{cVal}
		}
		if _, hasType := node["type"]; !hasType {
			if inferred := inferJSONType(cVal); inferred != "" {
				node["type"] = inferred
			}
		}
		delete(node, "const")
	}

	// Desembrulha allOf (ex.: Pydantic combinando $ref em propriedade).
	unwrapAllOf(node, defs, depth)

	// Desembrulha anyOf / oneOf anuláveis (ex.: Optional[T] do FastMCP).
	unwrapNullableUnion(node, "anyOf", defs, depth)
	unwrapNullableUnion(node, "oneOf", defs, depth)

	// Recorre em properties.
	if rawProps, ok := node["properties"].(map[string]any); ok {
		cleanProps := make(map[string]any, len(rawProps))
		for k, v := range rawProps {
			if sub, ok := v.(map[string]any); ok {
				if clean := sanitizeSchemaNode(sub, defs, depth+1); clean != nil {
					cleanProps[k] = clean
				}
			} else {
				cleanProps[k] = map[string]any{"type": "string"}
			}
		}
		node["properties"] = cleanProps
	}

	// Garante consistência de required apenas com propriedades existentes.
	if rawReq, ok := node["required"]; ok {
		if props, hasProps := node["properties"].(map[string]any); hasProps {
			filtered := filterRequiredKeys(rawReq, props)
			if len(filtered) > 0 {
				node["required"] = filtered
			} else {
				delete(node, "required")
			}
		} else {
			delete(node, "required")
		}
	}

	// Infere type quando ausente mas estruturalmente evidente.
	if _, hasType := node["type"]; !hasType {
		if _, hasProps := node["properties"]; hasProps {
			node["type"] = "object"
		} else if _, hasItems := node["items"]; hasItems {
			node["type"] = "array"
		}
	}

	// Normaliza `items` quando existir ou quando `type == "array"` o exigir.
	if t, _ := node["type"].(string); t == "array" {
		node["items"] = sanitizeArrayItems(node["items"], defs, depth+1)
	} else if rawItems, hasItems := node["items"]; hasItems {
		node["items"] = sanitizeArrayItems(rawItems, defs, depth+1)
	}

	// Evita nó completamente vazio (sem type, enum, anyOf, oneOf).
	if len(node) == 0 {
		node["type"] = "string"
	} else if _, hasType := node["type"]; !hasType {
		if _, hasAny := node["anyOf"]; !hasAny {
			if _, hasOne := node["oneOf"]; !hasOne {
				node["type"] = "string"
			}
		}
	}

	return node
}

func sanitizeArrayItems(raw any, defs map[string]map[string]any, depth int) map[string]any {
	switch v := raw.(type) {
	case map[string]any:
		clean := sanitizeSchemaNode(v, defs, depth)
		if len(clean) == 0 {
			return map[string]any{"type": "string"}
		}
		return clean
	case []any:
		// Tuple validation (lista de schemas) não é aceita pelo Gemini; usa o primeiro válido.
		for _, elem := range v {
			if m, ok := elem.(map[string]any); ok {
				clean := sanitizeSchemaNode(m, defs, depth)
				if len(clean) > 0 {
					return clean
				}
			}
		}
	}
	return map[string]any{"type": "string"}
}

func resolveLocalRef(ref string, defs map[string]map[string]any) map[string]any {
	for _, prefix := range []string{"#/$defs/", "#/definitions/"} {
		if strings.HasPrefix(ref, prefix) {
			name := strings.TrimPrefix(ref, prefix)
			if def, ok := defs[name]; ok {
				return def
			}
		}
	}
	return nil
}

func normalizeTypeField(node map[string]any) {
	var candidates []string
	switch v := node["type"].(type) {
	case string:
		if strings.EqualFold(strings.TrimSpace(v), "null") {
			node["type"] = "string"
		}
		return
	case []string:
		candidates = v
	case []any:
		for _, elem := range v {
			if s, ok := elem.(string); ok {
				candidates = append(candidates, s)
			}
		}
	default:
		return
	}

	var nonNull []string
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c != "" && !strings.EqualFold(c, "null") {
			nonNull = append(nonNull, c)
		}
	}
	if len(nonNull) > 0 {
		node["type"] = nonNull[0]
	} else {
		node["type"] = "string"
	}
}

func unwrapAllOf(node map[string]any, defs map[string]map[string]any, depth int) {
	raw, exists := node["allOf"]
	if !exists {
		return
	}
	slice, ok := raw.([]any)
	if !ok {
		delete(node, "allOf")
		return
	}
	for _, item := range slice {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		clean := sanitizeSchemaNode(m, defs, depth+1)
		if clean == nil {
			continue
		}
		for k, v := range clean {
			switch k {
			case "properties":
				dst, hasDst := node["properties"].(map[string]any)
				if !hasDst {
					dst = map[string]any{}
					node["properties"] = dst
				}
				if src, ok := v.(map[string]any); ok {
					for pk, pv := range src {
						if _, exists := dst[pk]; !exists {
							dst[pk] = pv
						}
					}
				}
			case "required":
				var merged []any
				switch cur := node["required"].(type) {
				case []any:
					merged = append(merged, cur...)
				case []string:
					for _, s := range cur {
						merged = append(merged, s)
					}
				}
				switch add := v.(type) {
				case []any:
					merged = append(merged, add...)
				case []string:
					for _, s := range add {
						merged = append(merged, s)
					}
				}
				if len(merged) > 0 {
					node["required"] = merged
				}
			default:
				if _, alreadySet := node[k]; !alreadySet {
					node[k] = v
				}
			}
		}
	}
	delete(node, "allOf")
}

func unwrapNullableUnion(node map[string]any, key string, defs map[string]map[string]any, depth int) {
	raw, exists := node[key]
	if !exists {
		return
	}
	slice, ok := raw.([]any)
	if !ok {
		delete(node, key)
		return
	}

	var nonNull []map[string]any
	for _, item := range slice {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := m["type"].(string); strings.EqualFold(strings.TrimSpace(t), "null") {
			continue
		}
		if clean := sanitizeSchemaNode(m, defs, depth+1); clean != nil {
			nonNull = append(nonNull, clean)
		}
	}

	if len(nonNull) == 1 {
		for k, v := range nonNull[0] {
			if _, alreadySet := node[k]; !alreadySet {
				node[k] = v
			}
		}
		delete(node, key)
		return
	}

	if len(nonNull) == 0 {
		delete(node, key)
		if _, hasType := node["type"]; !hasType {
			node["type"] = "string"
		}
		return
	}

	out := make([]any, 0, len(nonNull))
	for _, m := range nonNull {
		out = append(out, m)
	}
	node[key] = out
}

func filterRequiredKeys(raw any, props map[string]any) []string {
	var out []string
	seen := map[string]bool{}
	add := func(k string) {
		if k == "" || seen[k] {
			return
		}
		if _, exists := props[k]; exists {
			seen[k] = true
			out = append(out, k)
		}
	}
	switch v := raw.(type) {
	case []string:
		for _, k := range v {
			add(k)
		}
	case []any:
		for _, elem := range v {
			if k, ok := elem.(string); ok {
				add(k)
			}
		}
	}
	return out
}

func inferJSONType(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case int, int32, int64:
		return "integer"
	case float32, float64:
		return "number"
	default:
		if v == nil {
			return ""
		}
		return fmt.Sprintf("%T", v)
	}
}

func cloneSchemaMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneSchemaValue(v)
	}
	return out
}

func cloneSchemaValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneSchemaMap(val)
	case []any:
		cp := make([]any, len(val))
		for i, item := range val {
			cp[i] = cloneSchemaValue(item)
		}
		return cp
	case []string:
		cp := make([]string, len(val))
		copy(cp, val)
		return cp
	default:
		return val
	}
}
