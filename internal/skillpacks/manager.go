// Package skillpacks sincroniza pacotes de skills por grupo de usuário a
// partir do backend de licenças/atualizações, mantendo instalação isolada e
// verificada por SHA-256 sem sobrescrever skills pessoais do usuário.
package skillpacks

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"geminidesktop-go/internal/skills"
)

const (
	maxArchiveBytes      = 10 * 1024 * 1024
	maxUncompressedBytes = 25 * 1024 * 1024
	maxArchiveEntries    = 300
)

var (
	ErrNotAuthenticated = errors.New("identidade indisponível para sincronizar pacotes de skills")
	ErrServerURLMissing = errors.New("URL do servidor de pacotes não configurada")
)

// AuthPayload fornece os dados de autenticação da licença atual.
type AuthPayload struct {
	Email          string
	IDToken        string
	ActivationCode string
	DeviceID       string
}

// AuthProvider resolve os dados de autenticação do usuário logado.
type AuthProvider func() (AuthPayload, bool)

// GroupInfo representa um grupo funcional atribuído à conta.
type GroupInfo struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// SkillMeta resume uma skill contida em um pacote.
type SkillMeta struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// PackState combina os metadados vindos do servidor com o estado local.
type PackState struct {
	Slug             string      `json:"slug"`
	Name             string      `json:"name"`
	Description      string      `json:"description"`
	Version          string      `json:"version"`
	SHA256           string      `json:"sha256"`
	Size             int64       `json:"size"`
	MinPlan          string      `json:"minPlan"`
	Unlocked         bool        `json:"unlocked"`
	Required         bool        `json:"required"`
	Groups           []string    `json:"groups"`
	DownloadURL      string      `json:"downloadUrl,omitempty"`
	Skills           []SkillMeta `json:"skills"`
	Enabled          bool        `json:"enabled"`
	Installed        bool        `json:"installed"`
	InstalledVersion string      `json:"installedVersion,omitempty"`
	InstalledSHA256  string      `json:"installedSha256,omitempty"`
	InstalledDir     string      `json:"installedDir,omitempty"`
}

// State é o estado persistido localmente da sincronização de pacotes.
type State struct {
	Plan       string      `json:"plan,omitempty"`
	Groups     []GroupInfo `json:"groups"`
	Packs      []PackState `json:"packs"`
	SyncHash   string      `json:"syncHash,omitempty"`
	LastSyncAt *time.Time  `json:"lastSyncAt,omitempty"`
	LastError  string      `json:"lastError,omitempty"`
}

// Config configura o gerenciador local de pacotes de skills.
type Config struct {
	BaseURL    string
	StateDir   string
	HTTPClient *http.Client
	Auth       AuthProvider
}

// Manager sincroniza e gerencia pacotes de skills em disco.
type Manager struct {
	cfg  Config
	http *http.Client

	mu    sync.Mutex
	state *State
}

type manifestResponse struct {
	Plan     string      `json:"plan"`
	Groups   []GroupInfo `json:"groups"`
	Packs    []PackState `json:"packs"`
	SyncHash string      `json:"syncHash"`
}

// New cria um gerenciador de pacotes de skills.
func New(cfg Config) *Manager {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Manager{cfg: cfg, http: cfg.HTTPClient}
}

func (m *Manager) stateDir() string {
	if strings.TrimSpace(m.cfg.StateDir) != "" {
		return strings.TrimSpace(m.cfg.StateDir)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".geminidesktop", "managed-skills")
}

func (m *Manager) statePath() string {
	dir := m.stateDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "state.json")
}

func (m *Manager) packsRoot() string {
	dir := m.stateDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "packs")
}

// Status retorna o estado em memória ou disco sem fazer rede.
func (m *Manager) Status() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadStateLocked()
}

// ActiveManagedDirs devolve as pastas de skills instaladas para o Scanner.
func (m *Manager) ActiveManagedDirs() []skills.ManagedDir {
	m.mu.Lock()
	st := m.loadStateLocked()
	m.mu.Unlock()

	var dirs []skills.ManagedDir
	for _, p := range st.Packs {
		if !p.Installed || !p.Enabled || !p.Unlocked || strings.TrimSpace(p.InstalledDir) == "" {
			continue
		}
		if info, err := os.Stat(p.InstalledDir); err == nil && info.IsDir() {
			dirs = append(dirs, skills.ManagedDir{
				Dir:      p.InstalledDir,
				PackSlug: p.Slug,
				PackName: p.Name,
			})
		}
	}
	return dirs
}

// Sync consulta o manifesto no servidor, instala/atualiza pacotes habilitados
// e remove pacotes que não pertencem mais aos grupos da licença.
func (m *Manager) Sync(ctx context.Context) (*State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	prev := m.loadStateLocked()
	baseURL := strings.TrimRight(strings.TrimSpace(m.cfg.BaseURL), "/")
	if baseURL == "" {
		prev.LastError = ErrServerURLMissing.Error()
		_ = m.saveStateLocked(prev)
		return &prev, ErrServerURLMissing
	}
	if m.cfg.Auth == nil {
		prev.LastError = ErrNotAuthenticated.Error()
		_ = m.saveStateLocked(prev)
		return &prev, ErrNotAuthenticated
	}
	auth, ok := m.cfg.Auth()
	if !ok || (auth.Email == "" && auth.IDToken == "" && auth.ActivationCode == "") {
		prev.LastError = ErrNotAuthenticated.Error()
		_ = m.saveStateLocked(prev)
		return &prev, ErrNotAuthenticated
	}

	manifest, err := m.fetchManifest(ctx, baseURL, auth)
	if err != nil {
		prev.LastError = err.Error()
		_ = m.saveStateLocked(prev)
		return &prev, err
	}

	prevBySlug := make(map[string]PackState, len(prev.Packs))
	for _, p := range prev.Packs {
		prevBySlug[p.Slug] = p
	}

	desiredSlugs := make(map[string]bool, len(manifest.Packs))
	nextPacks := make([]PackState, 0, len(manifest.Packs))
	var syncErrs []string

	for _, remote := range manifest.Packs {
		desiredSlugs[remote.Slug] = true
		old, hadOld := prevBySlug[remote.Slug]

		// Pacote obrigatório é sempre habilitado; opcional preserva preferência local
		// (padrão desligado se nunca foi habilitado).
		enabled := remote.Required
		if !remote.Required && hadOld {
			enabled = old.Enabled
		}
		remote.Enabled = enabled

		if !remote.Unlocked || !enabled {
			if hadOld && old.InstalledDir != "" {
				_ = os.RemoveAll(old.InstalledDir)
			}
			remote.Installed = false
			remote.InstalledVersion = ""
			remote.InstalledSHA256 = ""
			remote.InstalledDir = ""
			nextPacks = append(nextPacks, remote)
			continue
		}

		targetDir := filepath.Join(m.packsRoot(), remote.Slug)
		alreadyValid := hadOld &&
			old.Installed &&
			old.InstalledSHA256 == remote.SHA256 &&
			old.InstalledDir == targetDir &&
			dirExists(targetDir)

		if alreadyValid {
			remote.Installed = true
			remote.InstalledVersion = old.InstalledVersion
			remote.InstalledSHA256 = old.InstalledSHA256
			remote.InstalledDir = targetDir
			nextPacks = append(nextPacks, remote)
			continue
		}

		if err := m.downloadAndInstall(ctx, baseURL, auth, remote, targetDir); err != nil {
			syncErrs = append(syncErrs, fmt.Sprintf("%s: %v", remote.Slug, err))
			// Preserva versão antiga instalada caso falhe rede/download.
			if hadOld && old.Installed && dirExists(old.InstalledDir) {
				remote.Installed = true
				remote.InstalledVersion = old.InstalledVersion
				remote.InstalledSHA256 = old.InstalledSHA256
				remote.InstalledDir = old.InstalledDir
			}
			nextPacks = append(nextPacks, remote)
			continue
		}

		remote.Installed = true
		remote.InstalledVersion = remote.Version
		remote.InstalledSHA256 = remote.SHA256
		remote.InstalledDir = targetDir
		nextPacks = append(nextPacks, remote)
	}

	// Remove pacotes órfãos (usuário saiu do grupo ou pacote foi desativado).
	if root := m.packsRoot(); root != "" {
		if entries, err := os.ReadDir(root); err == nil {
			for _, e := range entries {
				if e.IsDir() && !desiredSlugs[e.Name()] {
					_ = os.RemoveAll(filepath.Join(root, e.Name()))
				}
			}
		}
	}

	now := time.Now().UTC()
	next := State{
		Plan:       manifest.Plan,
		Groups:     nonNilGroups(manifest.Groups),
		Packs:      nextPacks,
		SyncHash:   manifest.SyncHash,
		LastSyncAt: &now,
		LastError:  strings.Join(syncErrs, "; "),
	}
	if err := m.saveStateLocked(next); err != nil {
		return &next, err
	}
	if next.LastError != "" {
		return &next, errors.New(next.LastError)
	}
	return &next, nil
}

// TogglePack ativa ou desativa um pacote opcional localmente.
func (m *Manager) TogglePack(ctx context.Context, slug string, enabled bool) (*State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.loadStateLocked()
	slug = strings.ToLower(strings.TrimSpace(slug))
	idx := -1
	for i := range st.Packs {
		if st.Packs[i].Slug == slug {
			idx = i
			break
		}
	}
	if idx == -1 {
		return &st, fmt.Errorf("pacote %q não encontrado para sua conta", slug)
	}
	p := st.Packs[idx]
	if p.Required {
		return &st, fmt.Errorf("pacote %q é obrigatório para o seu grupo", slug)
	}
	if !enabled {
		if p.InstalledDir != "" {
			_ = os.RemoveAll(p.InstalledDir)
		}
		p.Enabled = false
		p.Installed = false
		p.InstalledVersion = ""
		p.InstalledSHA256 = ""
		p.InstalledDir = ""
		st.Packs[idx] = p
		_ = m.saveStateLocked(st)
		return &st, nil
	}

	if !p.Unlocked {
		return &st, fmt.Errorf("pacote %q requer o plano %s", slug, p.MinPlan)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(m.cfg.BaseURL), "/")
	if baseURL == "" || m.cfg.Auth == nil {
		return &st, ErrNotAuthenticated
	}
	auth, ok := m.cfg.Auth()
	if !ok {
		return &st, ErrNotAuthenticated
	}
	targetDir := filepath.Join(m.packsRoot(), p.Slug)
	if err := m.downloadAndInstall(ctx, baseURL, auth, p, targetDir); err != nil {
		return &st, err
	}
	p.Enabled = true
	p.Installed = true
	p.InstalledVersion = p.Version
	p.InstalledSHA256 = p.SHA256
	p.InstalledDir = targetDir
	st.Packs[idx] = p
	_ = m.saveStateLocked(st)
	return &st, nil
}

func (m *Manager) fetchManifest(ctx context.Context, baseURL string, auth AuthPayload) (manifestResponse, error) {
	body, status, err := m.postAuthJSON(ctx, baseURL+"/api/skills/manifest", auth)
	if err != nil {
		return manifestResponse{}, err
	}
	if status != http.StatusOK {
		return manifestResponse{}, extractServerErr(status, body)
	}
	var resp manifestResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return manifestResponse{}, fmt.Errorf("manifesto inválido: %w", err)
	}
	return resp, nil
}

func (m *Manager) downloadAndInstall(ctx context.Context, baseURL string, auth AuthPayload, pack PackState, targetDir string) error {
	if strings.TrimSpace(pack.DownloadURL) == "" {
		return errors.New("URL de download ausente")
	}
	dlURL := pack.DownloadURL
	if strings.HasPrefix(dlURL, "/") {
		dlURL = baseURL + dlURL
	}

	rawBody, status, err := m.postAuthJSON(ctx, dlURL, auth)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return extractServerErr(status, rawBody)
	}
	if int64(len(rawBody)) > maxArchiveBytes {
		return fmt.Errorf("pacote excede %d bytes", maxArchiveBytes)
	}

	sum := sha256.Sum256(rawBody)
	gotHex := hex.EncodeToString(sum[:])
	if pack.SHA256 != "" && !strings.EqualFold(gotHex, pack.SHA256) {
		return fmt.Errorf("SHA-256 divergente (esperado %s, recebido %s)", pack.SHA256, gotHex)
	}

	return extractZipSafely(rawBody, targetDir)
}

func extractZipSafely(archiveBytes []byte, targetDir string) error {
	zr, err := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
	if err != nil {
		return fmt.Errorf("zip inválido: %w", err)
	}
	if len(zr.File) == 0 || len(zr.File) > maxArchiveEntries {
		return errors.New("quantidade de arquivos inválida no pacote")
	}

	parent := filepath.Dir(targetDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp(parent, filepath.Base(targetDir)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	var totalUncompressed uint64
	for _, f := range zr.File {
		name := filepath.ToSlash(f.Name)
		if name == "" || strings.HasPrefix(name, "/") || strings.ContainsRune(name, '\x00') {
			return fmt.Errorf("entrada inválida no zip: %q", f.Name)
		}
		clean := filepath.Clean(filepath.FromSlash(name))
		if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(clean) {
			return fmt.Errorf("path traversal bloqueado no zip: %q", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink não permitido no pacote: %q", f.Name)
		}

		destPath := filepath.Join(tmpDir, clean)
		if !strings.HasPrefix(destPath, tmpDir+string(filepath.Separator)) && destPath != tmpDir {
			return fmt.Errorf("destino fora da pasta do pacote: %q", f.Name)
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(destPath, 0o755); err != nil {
				return err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		limited := io.LimitReader(rc, maxArchiveBytes+1)
		data, readErr := io.ReadAll(limited)
		_ = rc.Close()
		if readErr != nil {
			return readErr
		}
		if len(data) > maxArchiveBytes {
			return fmt.Errorf("arquivo %q excede tamanho máximo", f.Name)
		}
		totalUncompressed += uint64(len(data))
		if totalUncompressed > maxUncompressedBytes {
			return errors.New("conteúdo descompactado excede limite máximo")
		}
		if err := os.WriteFile(destPath, data, 0o644); err != nil {
			return err
		}
	}

	backupDir := targetDir + ".old"
	_ = os.RemoveAll(backupDir)
	if dirExists(targetDir) {
		if err := os.Rename(targetDir, backupDir); err != nil {
			return err
		}
	}
	if err := os.Rename(tmpDir, targetDir); err != nil {
		if dirExists(backupDir) {
			_ = os.Rename(backupDir, targetDir)
		}
		return err
	}
	_ = os.RemoveAll(backupDir)
	return nil
}

func (m *Manager) postAuthJSON(ctx context.Context, rawURL string, auth AuthPayload) ([]byte, int, error) {
	payload := map[string]string{}
	if auth.Email != "" {
		payload["email"] = auth.Email
	}
	if auth.IDToken != "" {
		payload["idToken"] = auth.IDToken
	}
	if auth.ActivationCode != "" {
		payload["activationCode"] = auth.ActivationCode
	}
	if auth.DeviceID != "" {
		payload["deviceId"] = auth.DeviceID
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(raw))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxArchiveBytes+4096))
	return body, resp.StatusCode, err
}

func extractServerErr(status int, body []byte) error {
	var parsed struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil && strings.TrimSpace(parsed.Error) != "" {
		return fmt.Errorf("HTTP %d: %s", status, parsed.Error)
	}
	return fmt.Errorf("HTTP %d ao consultar servidor de skills", status)
}

func (m *Manager) loadStateLocked() State {
	if m.state != nil {
		return cloneState(*m.state)
	}
	p := m.statePath()
	if p == "" {
		return State{Groups: []GroupInfo{}, Packs: []PackState{}}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return State{Groups: []GroupInfo{}, Packs: []PackState{}}
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return State{Groups: []GroupInfo{}, Packs: []PackState{}}
	}
	st.Groups = nonNilGroups(st.Groups)
	if st.Packs == nil {
		st.Packs = []PackState{}
	}
	m.state = &st
	return cloneState(st)
}

func (m *Manager) saveStateLocked(st State) error {
	st.Groups = nonNilGroups(st.Groups)
	if st.Packs == nil {
		st.Packs = []PackState{}
	}
	cp := cloneState(st)
	m.state = &cp

	p := m.statePath()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func cloneState(st State) State {
	cp := st
	cp.Groups = append([]GroupInfo(nil), st.Groups...)
	cp.Packs = append([]PackState(nil), st.Packs...)
	return cp
}

func nonNilGroups(g []GroupInfo) []GroupInfo {
	if g == nil {
		return []GroupInfo{}
	}
	return g
}

func dirExists(p string) bool {
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}
