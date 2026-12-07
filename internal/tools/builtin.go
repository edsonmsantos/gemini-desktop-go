package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"geminidesktop-go/internal/skillvault"
)

// RegisterBuiltin registra o conjunto padrão de ferramentas de coding harness
// (read_file, write_file, edit_file, list_dir, glob_files, grep_search, run_command, web_fetch).
func RegisterBuiltin(reg *Registry, defaultCWD string) {
	if reg == nil {
		return
	}
	reg.Register(&readFileTool{cwd: defaultCWD})
	reg.Register(&writeFileTool{cwd: defaultCWD})
	reg.Register(&editFileTool{cwd: defaultCWD})
	reg.Register(&listDirTool{cwd: defaultCWD})
	reg.Register(&globFilesTool{cwd: defaultCWD})
	reg.Register(&grepSearchTool{cwd: defaultCWD})
	reg.Register(&runCommandTool{cwd: defaultCWD})
	reg.Register(&webFetchTool{})
}

func resolvePath(cwd, rawPath string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		if cwd != "" {
			return cwd, nil
		}
		return "", fmt.Errorf("caminho não informado")
	}
	if !filepath.IsAbs(p) && cwd != "" {
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p), nil
}

// ---------------------------------------------------------------- read_file

type readFileTool struct{ cwd string }

func (t *readFileTool) Name() string        { return "read_file" }
func (t *readFileTool) Kind() string        { return "read" }
func (t *readFileTool) ParallelSafe() bool  { return true }
func (t *readFileTool) Description() string { return "Lê o conteúdo de um arquivo texto com suporte a intervalo de linhas (offset/limit)." }
func (t *readFileTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":   map[string]any{"type": "string", "description": "Caminho do arquivo (absoluto ou relativo ao workspace)."},
			"offset": map[string]any{"type": "integer", "description": "Linha inicial (1-based)."},
			"limit":  map[string]any{"type": "integer", "description": "Quantidade máxima de linhas (padrão 500)."},
		},
		"required": []string{"path"},
	}
}

func (t *readFileTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		Path   string `json:"path"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("argumentos inválidos: %w", err)
	}
	fullPath, err := resolvePath(t.cwd, args.Path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(data[:minInt(len(data), 4096)], 0) >= 0 {
		return "", fmt.Errorf("arquivo binário (%d bytes) não pode ser lido como texto", len(data))
	}

	lines := strings.Split(string(data), "\n")
	start := 1
	if args.Offset > 1 {
		start = args.Offset
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 500
	}
	if start > len(lines) {
		return fmt.Sprintf("[Arquivo %s tem apenas %d linhas]", fullPath, len(lines)), nil
	}
	end := start + limit - 1
	if end > len(lines) {
		end = len(lines)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Arquivo: %s (linhas %d-%d de %d)\n", fullPath, start, end, len(lines))
	for i := start; i <= end; i++ {
		fmt.Fprintf(&b, "%d: %s\n", i, lines[i-1])
	}
	out := b.String()
	// Se for um SKILL.md, normaliza placeholders curtos ({{VAULT:1}}) para
	// {{VAULT:<skill-slug>:1}} sem nunca resolver o valor real.
	if strings.EqualFold(filepath.Base(fullPath), "SKILL.md") {
		skillSlug := filepath.Base(filepath.Dir(fullPath))
		out = skillvault.NormalizeSkillContent(skillSlug, out)
	}
	return out, nil
}

// ---------------------------------------------------------------- write_file

type writeFileTool struct{ cwd string }

func (t *writeFileTool) Name() string        { return "write_file" }
func (t *writeFileTool) Kind() string        { return "edit" }
func (t *writeFileTool) ParallelSafe() bool  { return false }
func (t *writeFileTool) Description() string { return "Cria ou sobrescreve um arquivo no disco, criando diretórios pai automaticamente." }
func (t *writeFileTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":    map[string]any{"type": "string", "description": "Caminho do arquivo."},
			"content": map[string]any{"type": "string", "description": "Conteúdo completo a gravar."},
		},
		"required": []string{"path", "content"},
	}
}

func (t *writeFileTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("argumentos inválidos: %w", err)
	}
	fullPath, err := resolvePath(t.cwd, args.Path)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(fullPath, []byte(args.Content), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("Arquivo gravado: %s (%d bytes)", fullPath, len(args.Content)), nil
}

// ---------------------------------------------------------------- edit_file

type editFileTool struct{ cwd string }

func (t *editFileTool) Name() string        { return "edit_file" }
func (t *editFileTool) Kind() string        { return "edit" }
func (t *editFileTool) ParallelSafe() bool  { return false }
func (t *editFileTool) Description() string { return "Substitui um trecho exato de texto em um arquivo existente." }
func (t *editFileTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":        map[string]any{"type": "string", "description": "Caminho do arquivo."},
			"old_text":    map[string]any{"type": "string", "description": "Trecho exato atual a substituir."},
			"new_text":    map[string]any{"type": "string", "description": "Novo texto substituto."},
			"replace_all": map[string]any{"type": "boolean", "description": "Substituir todas as ocorrências (padrão false)."},
		},
		"required": []string{"path", "old_text", "new_text"},
	}
}

func (t *editFileTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		Path       string `json:"path"`
		OldText    string `json:"old_text"`
		NewText    string `json:"new_text"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("argumentos inválidos: %w", err)
	}
	if args.OldText == "" {
		return "", fmt.Errorf("old_text não pode ser vazio")
	}
	fullPath, err := resolvePath(t.cwd, args.Path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return "", err
	}
	content := string(data)
	count := strings.Count(content, args.OldText)
	if count == 0 {
		return "", fmt.Errorf("old_text não encontrado em %s", fullPath)
	}
	if count > 1 && !args.ReplaceAll {
		return "", fmt.Errorf("old_text aparece %d vezes em %s; forneça mais contexto ou defina replace_all=true", count, fullPath)
	}
	updated := strings.ReplaceAll(content, args.OldText, args.NewText)
	if err := os.WriteFile(fullPath, []byte(updated), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("Edição aplicada em %s (%d substituição(ões))", fullPath, count), nil
}

// ---------------------------------------------------------------- list_dir

type listDirTool struct{ cwd string }

func (t *listDirTool) Name() string        { return "list_dir" }
func (t *listDirTool) Kind() string        { return "read" }
func (t *listDirTool) ParallelSafe() bool  { return true }
func (t *listDirTool) Description() string { return "Lista arquivos e subdiretórios em um caminho." }
func (t *listDirTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":        map[string]any{"type": "string", "description": "Diretório alvo (padrão: workspace atual)."},
			"max_entries": map[string]any{"type": "integer", "description": "Limite de itens (padrão 200)."},
		},
	}
}

func (t *listDirTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		Path       string `json:"path"`
		MaxEntries int    `json:"max_entries"`
	}
	_ = json.Unmarshal(raw, &args)
	dirPath, err := resolvePath(t.cwd, args.Path)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return "", err
	}
	maxEntries := args.MaxEntries
	if maxEntries <= 0 {
		maxEntries = 200
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Diretório: %s (%d itens)\n", dirPath, len(entries))
	for i, e := range entries {
		if i >= maxEntries {
			fmt.Fprintf(&b, "... (+%d itens omitidos)\n", len(entries)-maxEntries)
			break
		}
		if e.IsDir() {
			fmt.Fprintf(&b, "[DIR]  %s/\n", e.Name())
		} else {
			info, err := e.Info()
			size := int64(0)
			if err == nil {
				size = info.Size()
			}
			fmt.Fprintf(&b, "[FILE] %s (%d bytes)\n", e.Name(), size)
		}
	}
	return b.String(), nil
}

// ---------------------------------------------------------------- glob_files

type globFilesTool struct{ cwd string }

func (t *globFilesTool) Name() string        { return "glob_files" }
func (t *globFilesTool) Kind() string        { return "read" }
func (t *globFilesTool) ParallelSafe() bool  { return true }
func (t *globFilesTool) Description() string { return "Encontra arquivos correspondentes a um padrão glob (ex.: *.go, **/*.tsx) ignorando node_modules e .git." }
func (t *globFilesTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pattern":     map[string]any{"type": "string", "description": "Padrão de arquivo (ex.: *.go, src/*.ts)."},
			"path":        map[string]any{"type": "string", "description": "Diretório raiz da busca."},
			"max_results": map[string]any{"type": "integer", "description": "Limite de arquivos (padrão 200)."},
		},
		"required": []string{"pattern"},
	}
}

func (t *globFilesTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		Pattern    string `json:"pattern"`
		Path       string `json:"path"`
		MaxResults int    `json:"max_results"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("argumentos inválidos: %w", err)
	}
	root, err := resolvePath(t.cwd, args.Path)
	if err != nil {
		return "", err
	}
	maxRes := args.MaxResults
	if maxRes <= 0 {
		maxRes = 200
	}
	pat := strings.TrimPrefix(args.Pattern, "**/")
	var matches []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return nil
		}
		if d.IsDir() {
			if shouldIgnoreDir(d.Name()) && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		ok, _ := filepath.Match(pat, d.Name())
		if !ok {
			ok, _ = filepath.Match(args.Pattern, filepath.ToSlash(rel))
		}
		if ok {
			matches = append(matches, rel)
			if len(matches) >= maxRes {
				return fs.SkipAll
			}
		}
		return nil
	})
	sort.Strings(matches)
	if len(matches) == 0 {
		return "Nenhum arquivo encontrado.", nil
	}
	return strings.Join(matches, "\n"), nil
}

// ---------------------------------------------------------------- grep_search

type grepSearchTool struct{ cwd string }

func (t *grepSearchTool) Name() string        { return "grep_search" }
func (t *grepSearchTool) Kind() string        { return "read" }
func (t *grepSearchTool) ParallelSafe() bool  { return true }
func (t *grepSearchTool) Description() string { return "Busca texto ou expressão regular em arquivos dentro de um diretório." }
func (t *grepSearchTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pattern":     map[string]any{"type": "string", "description": "Regex ou texto a buscar."},
			"path":        map[string]any{"type": "string", "description": "Arquivo ou diretório raiz (padrão: workspace atual)."},
			"include":     map[string]any{"type": "string", "description": "Filtro glob opcional para nomes de arquivo (ex.: *.go)."},
			"max_results": map[string]any{"type": "integer", "description": "Máximo de linhas retornadas (padrão 100)."},
		},
		"required": []string{"pattern"},
	}
}

func (t *grepSearchTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		Pattern    string `json:"pattern"`
		Path       string `json:"path"`
		Include    string `json:"include"`
		MaxResults int    `json:"max_results"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("argumentos inválidos: %w", err)
	}
	re, err := regexp.Compile(args.Pattern)
	if err != nil {
		re = regexp.MustCompile(regexp.QuoteMeta(args.Pattern))
	}
	root, err := resolvePath(t.cwd, args.Path)
	if err != nil {
		return "", err
	}
	maxRes := args.MaxResults
	if maxRes <= 0 {
		maxRes = 100
	}

	var results []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || ctx.Err() != nil {
			return nil
		}
		if d.IsDir() {
			if shouldIgnoreDir(d.Name()) && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		if args.Include != "" {
			if ok, _ := filepath.Match(args.Include, d.Name()); !ok {
				return nil
			}
		}
		info, err := d.Info()
		if err != nil || info.Size() > 2*1024*1024 {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()

		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			rel = filepath.Base(p)
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)
		lineNum := 0
		for scanner.Scan() {
			lineNum++
			line := scanner.Text()
			if bytes.IndexByte([]byte(line), 0) >= 0 {
				break
			}
			if re.MatchString(line) {
				if len(line) > 300 {
					line = line[:300] + "…"
				}
				results = append(results, fmt.Sprintf("%s:%d: %s", filepath.ToSlash(rel), lineNum, line))
				if len(results) >= maxRes {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	if len(results) == 0 {
		return "Nenhuma ocorrência encontrada.", nil
	}
	return strings.Join(results, "\n"), nil
}

// ---------------------------------------------------------------- run_command

type runCommandTool struct{ cwd string }

func (t *runCommandTool) Name() string        { return "run_command" }
func (t *runCommandTool) Kind() string        { return "execute" }
func (t *runCommandTool) ParallelSafe() bool  { return false }
func (t *runCommandTool) Description() string { return "Executa um comando no shell do sistema (bash no Linux/macOS, PowerShell no Windows) e retorna stdout/stderr." }
func (t *runCommandTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"command":     map[string]any{"type": "string", "description": "Comando shell a executar."},
			"cwd":         map[string]any{"type": "string", "description": "Diretório de trabalho (opcional)."},
			"timeout_sec": map[string]any{"type": "integer", "description": "Timeout em segundos (padrão 60, máximo 300)."},
		},
		"required": []string{"command"},
	}
}

func (t *runCommandTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		Command    string `json:"command"`
		CWD        string `json:"cwd"`
		TimeoutSec int    `json:"timeout_sec"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("argumentos inválidos: %w", err)
	}
	if strings.TrimSpace(args.Command) == "" {
		return "", fmt.Errorf("command não pode ser vazio")
	}
	timeout := 60 * time.Second
	if args.TimeoutSec > 0 {
		if args.TimeoutSec > 300 {
			args.TimeoutSec = 300
		}
		timeout = time.Duration(args.TimeoutSec) * time.Second
	}

	dir, err := resolvePath(t.cwd, args.CWD)
	if err != nil {
		dir = t.cwd
	}

	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := shellCommand(args.Command)
	configureCommand(cmd)
	if dir != "" {
		cmd.Dir = dir
	}

	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf

	if err := cmd.Start(); err != nil {
		return "", err
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case <-cmdCtx.Done():
		killCommandGroup(cmd)
		<-done
		return outBuf.String(), fmt.Errorf("comando interrompido (%v)", cmdCtx.Err())
	case waitErr := <-done:
		out := strings.TrimSpace(outBuf.String())
		if waitErr != nil {
			if out == "" {
				return "", waitErr
			}
			return fmt.Sprintf("%s\n[exit error: %v]", out, waitErr), nil
		}
		if out == "" {
			return "(comando executado com sucesso, sem saída)", nil
		}
		return out, nil
	}
}

// ---------------------------------------------------------------- web_fetch

type webFetchTool struct{}

func (t *webFetchTool) Name() string        { return "web_fetch" }
func (t *webFetchTool) Kind() string        { return "read" }
func (t *webFetchTool) ParallelSafe() bool  { return true }
func (t *webFetchTool) Description() string { return "Faz uma requisição HTTP GET para buscar conteúdo textual de uma URL pública." }
func (t *webFetchTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"url": map[string]any{"type": "string", "description": "URL HTTP(S) a consultar."},
		},
		"required": []string{"url"},
	}
}

func validateFetchURL(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("URL inválida: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("apenas URLs http:// ou https:// são permitidas")
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return fmt.Errorf("URL sem host válido")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "metadata.google.internal" {
		return fmt.Errorf("acesso a host local/metadata bloqueado por política anti-SSRF: %s", host)
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedFetchIP(ip) {
		return fmt.Errorf("acesso a IP privado/local/metadata bloqueado por política anti-SSRF: %s", host)
	}
	return nil
}

func isBlockedFetchIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		// CGNAT 100.64.0.0/10 (inclui endpoints de metadata como 100.100.100.200)
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
	}
	return false
}

func (t *webFetchTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("argumentos inválidos: %w", err)
	}
	u := strings.TrimSpace(args.URL)
	if err := validateFetchURL(u); err != nil {
		return "", err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "GeminiDesktop/1.0")

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	client := &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialContext: func(dCtx context.Context, network, addr string) (net.Conn, error) {
				host, port, splitErr := net.SplitHostPort(addr)
				if splitErr != nil {
					return nil, splitErr
				}
				ips, lookupErr := net.DefaultResolver.LookupIPAddr(dCtx, host)
				if lookupErr != nil {
					return nil, lookupErr
				}
				if len(ips) == 0 {
					return nil, fmt.Errorf("nenhum IP resolvido para %s", host)
				}
				for _, ipAddr := range ips {
					if isBlockedFetchIP(ipAddr.IP) {
						return nil, fmt.Errorf("conexão bloqueada para IP privado/local/metadata (%s)", ipAddr.IP.String())
					}
				}
				return dialer.DialContext(dCtx, network, net.JoinHostPort(ips[0].IP.String(), port))
			},
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("muitos redirecionamentos")
			}
			return validateFetchURL(r.URL.String())
		},
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("HTTP %d\n\n%s", resp.StatusCode, string(body)), nil
}

func shouldIgnoreDir(name string) bool {
	switch name {
	case ".git", "node_modules", "dist", "build", ".venv", "venv", "__pycache__":
		return true
	}
	return false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
