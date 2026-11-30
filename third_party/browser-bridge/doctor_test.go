package main

import (
	"encoding/json"
	"testing"
)

func TestDoctor_JSONStructure(t *testing.T) {
	doc := RunDoctorDiagnostics(DoctorOptions{Port: 9223})
	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("falha ao serializar doctor para JSON: %v", err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(jsonBytes, &parsed); err != nil {
		t.Fatalf("falha ao parsear JSON do doctor: %v", err)
	}

	requiredKeys := []string{"daemon_mode", "port", "extension_id_expected", "policies", "agy_path", "token_present"}
	for _, k := range requiredKeys {
		if _, ok := parsed[k]; !ok {
			t.Errorf("chave %q ausente no relatório do doctor: %s", k, string(jsonBytes))
		}
	}
}
