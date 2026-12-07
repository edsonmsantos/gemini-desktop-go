package server

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"geminidesktop-go/internal/llm"
	"geminidesktop-go/internal/store"
)

// fakeProvider expõe um catálogo fixo para testar a resolução de modelos.
type fakeProvider struct {
	specs []llm.ModelSpec
}

func (f *fakeProvider) ListModels(ctx context.Context) ([]llm.ModelSpec, error) {
	return f.specs, nil
}
func (f *fakeProvider) Stream(ctx context.Context, req llm.Request, onEvent func(llm.StreamEvent)) (*llm.Message, *llm.Usage, error) {
	return nil, nil, nil
}

// Regressão: após trocar de motor, o model_id salvo pertencia ao motor anterior
// (ex.: "opencode/...") e o provedor nativo respondia HTTP 400. O turno deve
// cair no modelo padrão/válido do catálogo em vez de falhar.
func TestResolveNativeModel_IncompativelCaiNoPadrao(t *testing.T) {
	provider := &fakeProvider{specs: []llm.ModelSpec{
		{ID: "deepseek-flash", Name: "DeepSeek Flash"},
		{ID: "deepseek-v4-pro", Name: "DeepSeek V4 Pro"},
	}}
	s := &Server{engineDefaultModel: "deepseek-v4-pro"}

	if got := s.resolveNativeModel(context.Background(), provider, "deepseek-flash"); got != "deepseek-flash" {
		t.Fatalf("modelo válido deveria ser mantido, obteve %q", got)
	}
	if got := s.resolveNativeModel(context.Background(), provider, "opencode/deepseek-v4.1-flash-free"); got != "deepseek-v4-pro" {
		t.Fatalf("modelo inválido deveria cair no padrão, obteve %q", got)
	}

	s2 := &Server{} // sem default: usa o primeiro do catálogo
	if got := s2.resolveNativeModel(context.Background(), provider, "opencode/x"); got != "deepseek-flash" {
		t.Fatalf("sem default deveria usar o primeiro do catálogo, obteve %q", got)
	}
}

// Regressão: criar sessão ACP precisa de folga acima do timeout interno do
// agente (~80s quando um MCP trava). Um valor curto gerava "tempo expirou".
func TestSessionInitCtx_LimiteSuficiente(t *testing.T) {
	if sessionInitTimeout < 100*time.Second {
		t.Fatalf("sessionInitTimeout muito curto: %s", sessionInitTimeout)
	}
	ctx, cancel := sessionInitCtx(context.Background())
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("esperava deadline no contexto de init de sessão")
	}
	if d := time.Until(deadline); d < 90*time.Second {
		t.Fatalf("deadline curto demais: %s", d)
	}
}

func TestSteerQueue_EnqueuePopClear(t *testing.T) {
	s := &Server{}

	s.enqueueSteer("conv1", "primeiro", nil)
	s.enqueueSteer("conv1", "segundo", []string{"/tmp/a.png"})

	item, ok := s.popSteer("conv1")
	if !ok || item.Text != "primeiro" {
		t.Fatalf("esperava 'primeiro', obteve %+v ok=%v", item, ok)
	}
	item, ok = s.popSteer("conv1")
	if !ok || item.Text != "segundo" || len(item.Files) != 1 {
		t.Fatalf("esperava 'segundo' com 1 arquivo, obteve %+v ok=%v", item, ok)
	}
	if _, ok := s.popSteer("conv1"); ok {
		t.Fatal("fila deveria estar vazia")
	}

	s.enqueueSteer("conv2", "x", nil)
	s.clearSteerQueue("conv2")
	if _, ok := s.popSteer("conv2"); ok {
		t.Fatal("clearSteerQueue deveria ter esvaziado a fila")
	}
}

func TestSteerQueue_IsoladaPorConversa(t *testing.T) {
	s := &Server{}
	s.enqueueSteer("a", "msg-a", nil)
	s.enqueueSteer("b", "msg-b", nil)
	item, ok := s.popSteer("b")
	if !ok || item.Text != "msg-b" {
		t.Fatalf("fila b isolada falhou: %+v ok=%v", item, ok)
	}
	item, ok = s.popSteer("a")
	if !ok || item.Text != "msg-a" {
		t.Fatalf("fila a isolada falhou: %+v ok=%v", item, ok)
	}
}

func TestOpenWithCatalog_Valido(t *testing.T) {
	catalog := openWithCatalog()
	if len(catalog) == 0 {
		t.Fatal("catálogo de apps não deveria ser vazio")
	}
	for _, c := range catalog {
		if c.ID == "" || c.Label == "" || len(c.Bins) == 0 {
			t.Fatalf("entrada de catálogo inválida: %+v", c)
		}
		if c.Args == nil {
			t.Fatalf("candidato %s sem gerador de args", c.ID)
		}
		if got := c.Args("/tmp/x"); len(got) == 0 {
			t.Fatalf("args vazios para %s", c.ID)
		}
	}

	if _, _, err := resolveOpenWith("app-inexistente-xyz"); err == nil {
		t.Fatal("esperava erro para app desconhecido")
	}
}

func TestGoal_StorageRoundTrip(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "goal.db")
	st, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatalf("abrir store: %v", err)
	}
	defer st.Close()

	if err := st.CreateConversation(&store.Conversation{ID: "c1", Title: "t", Agent: "native"}); err != nil {
		t.Fatalf("criar conversa: %v", err)
	}

	g, err := st.GetConversationGoal("c1")
	if err != nil || g != "" {
		t.Fatalf("goal inicial deveria ser vazio, obteve %q err=%v", g, err)
	}

	if err := st.SetConversationGoal("c1", "  entregar o relatório  "); err != nil {
		t.Fatalf("definir goal: %v", err)
	}
	g, _ = st.GetConversationGoal("c1")
	if g != "entregar o relatório" {
		t.Fatalf("goal não persistiu/normalizou: %q", g)
	}

	if err := st.SetConversationGoal("c1", "   "); err != nil {
		t.Fatalf("limpar goal: %v", err)
	}
	g, _ = st.GetConversationGoal("c1")
	if g != "" {
		t.Fatalf("goal deveria ter sido limpo, obteve %q", g)
	}
}
