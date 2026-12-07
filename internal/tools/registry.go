package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"geminidesktop-go/internal/llm"
)

// ApprovalPolicy define o modo de aprovação das ferramentas.
type ApprovalPolicy string

const (
	PolicyAsk   ApprovalPolicy = "ask"
	PolicyFull  ApprovalPolicy = "full"
	PolicyTotal ApprovalPolicy = "total"
)

// Tool define o contrato de uma ferramenta executável pelo harness nativo.
type Tool interface {
	Name() string
	Description() string
	Parameters() map[string]any
	ParallelSafe() bool
	// Kind descreve o tipo para UI/política: "read", "edit", "execute", "fetch", "mcp".
	Kind() string
	Execute(ctx context.Context, args json.RawMessage) (string, error)
}

// ApprovalFunc consulta a UI/usuário antes de executar uma ferramenta sensível.
type ApprovalFunc func(ctx context.Context, callID string, tool Tool, rawArgs map[string]any) (bool, error)

// Registry armazena as ferramentas registradas para o agente.
// Ferramentas marcadas como deferred ficam disponíveis para execução (Get/Run)
// mas não entram nos schemas enviados — só aparecem no índice compacto e são
// promovidas quando o modelo pede (ver ActivateByServer/SearchDeferred).
type Registry struct {
	mu       sync.RWMutex
	tools    map[string]Tool
	deferred map[string]bool
}

// NewRegistry cria um catálogo vazio de ferramentas.
func NewRegistry() *Registry {
	return &Registry{
		tools:    make(map[string]Tool),
		deferred: make(map[string]bool),
	}
}

// Register adiciona ou substitui uma ferramenta pelo nome.
func (r *Registry) Register(t Tool) {
	r.RegisterDeferred(t, false)
}

// RegisterDeferred registra a ferramenta mantendo-a fora dos schemas quando deferred.
func (r *Registry) RegisterDeferred(t Tool, deferred bool) {
	if r == nil || t == nil {
		return
	}
	r.mu.Lock()
	r.tools[t.Name()] = t
	if deferred {
		r.deferred[t.Name()] = true
	} else {
		delete(r.deferred, t.Name())
	}
	r.mu.Unlock()
}

// Activate torna a ferramenta visível nos schemas. Retorna true se existia.
func (r *Registry) Activate(name string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.tools[name]; !ok {
		return false
	}
	delete(r.deferred, name)
	return true
}

// ActivateByServer promove todas as ferramentas de um servidor MCP (ou de todas
// quando server == ""). Retorna os nomes ativados.
func (r *Registry) ActivateByServer(server string) []string {
	if r == nil {
		return nil
	}
	prefix := "mcp__" + server + "__"
	if server == "" {
		prefix = "mcp__"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for name := range r.deferred {
		if strings.HasPrefix(name, prefix) {
			delete(r.deferred, name)
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// DeferredServers agrupa as ferramentas inativas por servidor MCP, com os nomes
// de cada uma — material do índice compacto injetado no system prompt.
func (r *Registry) DeferredServers() map[string][]string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string][]string)
	for name, isDeferred := range r.deferred {
		if !isDeferred {
			continue
		}
		srv := "outros"
		if strings.HasPrefix(name, "mcp__") {
			rest := strings.TrimPrefix(name, "mcp__")
			if idx := strings.Index(rest, "__"); idx > 0 {
				srv = rest[:idx]
			}
		}
		out[srv] = append(out[srv], name)
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

// SearchDeferred procura ferramentas inativas por termo (nome, descrição ou
// servidor), devolvendo os nomes correspondentes.
func (r *Registry) SearchDeferred(query string, limit int) []string {
	if r == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	terms := strings.Fields(q)
	r.mu.RLock()
	defer r.mu.RUnlock()
	type hit struct {
		name  string
		score int
	}
	var hits []hit
	for name, isDeferred := range r.deferred {
		if !isDeferred {
			continue
		}
		t := r.tools[name]
		haystack := strings.ToLower(name + " " + t.Description())
		score := 0
		for _, term := range terms {
			if strings.Contains(haystack, term) {
				score++
				if strings.Contains(strings.ToLower(name), term) {
					score += 2
				}
			}
		}
		if score > 0 {
			hits = append(hits, hit{name: name, score: score})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].name < hits[j].name
	})
	if limit <= 0 || limit > len(hits) {
		limit = len(hits)
	}
	out := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		out = append(out, hits[i].name)
	}
	return out
}

// UnregisterPrefix remove ferramentas cujo nome começa com o prefixo informado.
func (r *Registry) UnregisterPrefix(prefix string) {
	if r == nil || prefix == "" {
		return
	}
	r.mu.Lock()
	for name := range r.tools {
		if strings.HasPrefix(name, prefix) {
			delete(r.tools, name)
			delete(r.deferred, name)
		}
	}
	r.mu.Unlock()
}

// Get busca uma ferramenta pelo nome.
func (r *Registry) Get(name string) (Tool, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	t, ok := r.tools[name]
	r.mu.RUnlock()
	return t, ok
}

// Schemas retorna os schemas JSON ordenados para envio ao modelo.
func (r *Registry) Schemas() []llm.ToolSchema {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		// Deferred: executa se chamada, mas não é anunciada em todo passo.
		if r.deferred[name] {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]llm.ToolSchema, 0, len(names))
	for _, name := range names {
		t := r.tools[name]
		out = append(out, llm.ToolSchema{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  llm.SanitizeToolSchema(t.Parameters()),
		})
	}
	r.mu.RUnlock()
	return out
}

// Pipeline executa ferramentas aplicando política de aprovação, timeout e spill de saída.
type Pipeline struct {
	Registry      *Registry
	Policy        ApprovalPolicy
	Approve       ApprovalFunc
	WorkspaceRoot string
	SpillDir      string
	MaxOutputLen  int // bytes; padrão 64 KiB
	// ResolveVault resolve placeholders {{VAULT:...}} em tempo de execução e
	// devolve uma função de redação para mascarar os valores em saídas/erros.
	ResolveVault func(ctx context.Context, toolName string, rawArgs json.RawMessage) (json.RawMessage, func(string) string, error)
}

// NeedsApproval informa se a política atual exige confirmação do usuário para a tool.
func (p *Pipeline) NeedsApproval(t Tool) bool {
	return p.needsApprovalForArgs(t, nil)
}

func (p *Pipeline) needsApprovalForArgs(t Tool, parsedArgs map[string]any) bool {
	if t == nil {
		return false
	}
	kind := t.Kind()
	if kind == "read" || kind == "todo" || kind == "question" || kind == "plan" || kind == "subagent" {
		return false
	}
	if kind == "edit" && p.Policy == PolicyFull && p.WorkspaceRoot != "" && parsedArgs != nil {
		if p.isPathOutsideWorkspace(parsedArgs) {
			// Em modo full/auto-accept, edições fora do workspace continuam exigindo confirmação.
			return true
		}
	}
	switch p.Policy {
	case PolicyTotal:
		return false
	case PolicyFull:
		// Em "full" (auto), edições dentro do workspace e leituras passam direto; shell e MCPs ainda pedem confirmação.
		return kind == "execute" || kind == "mcp"
	default: // PolicyAsk
		return true
	}
}

func (p *Pipeline) isPathOutsideWorkspace(parsedArgs map[string]any) bool {
	rawPath, _ := parsedArgs["path"].(string)
	if strings.TrimSpace(rawPath) == "" {
		return false
	}
	cand := rawPath
	if !filepath.IsAbs(cand) {
		cand = filepath.Join(p.WorkspaceRoot, cand)
	}
	cleanRoot := filepath.Clean(p.WorkspaceRoot)
	cleanCand := filepath.Clean(cand)
	rel, err := filepath.Rel(cleanRoot, cleanCand)
	if err != nil {
		return true
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Run executa uma chamada de ferramenta completa (pre-execute -> execute -> post-execute spill).
func (p *Pipeline) Run(ctx context.Context, callID, name, rawArgsJSON string) (string, error) {
	t, ok := p.Registry.Get(name)
	if !ok {
		return "", fmt.Errorf("ferramenta desconhecida: %s", name)
	}

	var parsedArgs map[string]any
	if strings.TrimSpace(rawArgsJSON) != "" {
		_ = json.Unmarshal([]byte(rawArgsJSON), &parsedArgs)
	}

	if p.needsApprovalForArgs(t, parsedArgs) && p.Approve != nil {
		allowed, err := p.Approve(ctx, callID, t, parsedArgs)
		if err != nil {
			return "", err
		}
		if !allowed {
			return "", fmt.Errorf("execução de %s negada pelo usuário", name)
		}
	}

	raw := json.RawMessage(strings.TrimSpace(rawArgsJSON))
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}

	var redactFn func(string) string
	if p.ResolveVault != nil && t.Name() != "read_file" && t.Name() != "write_file" && t.Name() != "edit_file" {
		resolvedRaw, fn, err := p.ResolveVault(ctx, t.Name(), raw)
		if err != nil {
			return "", err
		}
		raw = resolvedRaw
		redactFn = fn
	}

	out, err := t.Execute(ctx, raw)
	if redactFn != nil {
		out = redactFn(out)
		if err != nil {
			err = errors.New(redactFn(err.Error()))
		}
	}
	if err != nil {
		return out, err
	}

	return p.spillIfOversized(callID, out), nil
}

func (p *Pipeline) spillIfOversized(callID, output string) string {
	limit := p.MaxOutputLen
	if limit <= 0 {
		limit = 64 * 1024
	}
	if len(output) <= limit {
		return output
	}

	previewLen := limit / 2
	if previewLen < 4096 {
		previewLen = 4096
	}
	if previewLen > len(output) {
		previewLen = len(output)
	}
	preview := output[:previewLen]

	spillDir := p.SpillDir
	if spillDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			spillDir = filepath.Join(home, ".geminidesktop", "spill")
		}
	}
	if spillDir != "" && os.MkdirAll(spillDir, 0o700) == nil {
		safeID := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				return r
			}
			return '_'
		}, callID)
		if safeID == "" {
			safeID = fmt.Sprintf("spill_%d", time.Now().UnixNano())
		}
		spillPath := filepath.Join(spillDir, safeID+".txt")
		if os.WriteFile(spillPath, []byte(output), 0o600) == nil {
			return fmt.Sprintf("%s\n\n[Saída truncada: %d bytes exibidos de %d bytes totais. O conteúdo completo foi salvo em %s — use read_file com offset/limit se precisar ler o restante.]",
				preview, previewLen, len(output), spillPath)
		}
	}

	return fmt.Sprintf("%s\n\n[Saída truncada: %d bytes exibidos de %d bytes totais.]", preview, previewLen, len(output))
}
