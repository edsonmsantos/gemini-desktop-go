package config

import "testing"

func TestAgentModeForExecution(t *testing.T) {
	cases := map[string]string{
		ExecutionModeAsk:   "default",
		ExecutionModeFull:  "auto",
		ExecutionModeTotal: "auto",
		"":                 "default",
		"desconhecido":     "default",
	}
	for in, want := range cases {
		if got := AgentModeForExecution(in); got != want {
			t.Fatalf("AgentModeForExecution(%q) = %q, esperado %q", in, got, want)
		}
	}
}

func TestAutoApprovePermissions(t *testing.T) {
	if !AutoApprovePermissions(ExecutionModeTotal) {
		t.Fatal("total deveria auto-aprovar")
	}
	if AutoApprovePermissions(ExecutionModeFull) {
		t.Fatal("full NÃO deveria auto-aprovar")
	}
	if AutoApprovePermissions(ExecutionModeAsk) {
		t.Fatal("ask NÃO deveria auto-aprovar")
	}
}

func TestGetDefaultExecutionMode(t *testing.T) {
	var nilCfg *Config
	if got := nilCfg.GetDefaultExecutionMode(); got != ExecutionModeAsk {
		t.Fatalf("nil cfg: esperado ask, obteve %q", got)
	}

	if got := (&Config{}).GetDefaultExecutionMode(); got != ExecutionModeAsk {
		t.Fatalf("vazio: esperado ask, obteve %q", got)
	}

	for _, want := range []string{ExecutionModeAsk, ExecutionModeFull, ExecutionModeTotal} {
		if got := (&Config{DefaultExecutionMode: want}).GetDefaultExecutionMode(); got != want {
			t.Fatalf("%s: obteve %q", want, got)
		}
	}

	if got := (&Config{DefaultExecutionMode: "lixo"}).GetDefaultExecutionMode(); got != ExecutionModeAsk {
		t.Fatalf("lixo: esperado ask, obteve %q", got)
	}
}
