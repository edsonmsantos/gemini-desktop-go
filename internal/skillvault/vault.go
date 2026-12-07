// Package skillvault armazena localmente, de forma cifrada (AES-256-GCM), as
// credenciais preenchidas pelo usuário para skills que declaram placeholders
// numerados ({{VAULT:1}}, {{VAULT:skill-slug:1}}).
//
// Regra central de segurança: valores reais NUNCA são enviados ao modelo nem
// retornados pelas rotas HTTP de leitura. A substituição ocorre apenas na
// memória do executor de ferramentas em tempo de execução, com validação de
// domínio (allowed_domains) e redação de saídas/erros.
package skillvault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	// Aceita {{VAULT:1}} ou {{VAULT:meu-slug:1}} (e também {{SECRET_1}} por conveniência).
	placeholderRe = regexp.MustCompile(`\{\{(?:VAULT:(?:([a-zA-Z0-9._-]+):)?(\d+)|SECRET_(\d+))\}\}`)

	ErrSecretMissing   = errors.New("credencial não configurada no Vault")
	ErrDomainForbidden = errors.New("domínio atual não autorizado para esta credencial")
)

// SecretSpec descreve um campo confidencial declarado no frontmatter da skill.
type SecretSpec struct {
	ID             int      `yaml:"id" json:"id"`
	Label          string   `yaml:"label" json:"label"`
	Type           string   `yaml:"type" json:"type"` // "text" | "password"
	Required       bool     `yaml:"required" json:"required"`
	AllowedDomains []string `yaml:"allowed_domains" json:"allowedDomains,omitempty"`
}

// Entry representa um segredo armazenado (nunca serializado em respostas públicas).
type Entry struct {
	Value     string    `json:"value"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// EntryStatus expõe apenas o estado de preenchimento para a UI.
type EntryStatus struct {
	Configured bool       `json:"configured"`
	UpdatedAt  *time.Time `json:"updatedAt,omitempty"`
}

// ResolvedSecret carrega o valor resolvido e restrições para conferência no executor.
type ResolvedSecret struct {
	SkillSlug      string
	ID             int
	Value          string
	AllowedDomains []string
}

// Vault gerencia segredos cifrados em ~/.geminidesktop/vault.enc.
type Vault struct {
	baseDir string
	mu      sync.Mutex
	key     []byte
	data    map[string]map[int]Entry // skillSlug -> id -> Entry
}

// New cria ou abre o Vault no diretório informado (vazio usa ~/.geminidesktop).
func New(baseDir string) *Vault {
	if strings.TrimSpace(baseDir) == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			baseDir = filepath.Join(home, ".geminidesktop")
		}
	}
	return &Vault{baseDir: strings.TrimSpace(baseDir)}
}

func (v *Vault) vaultPath() string {
	if v.baseDir == "" {
		return ""
	}
	return filepath.Join(v.baseDir, "vault.enc")
}

func (v *Vault) keyPath() string {
	if v.baseDir == "" {
		return ""
	}
	return filepath.Join(v.baseDir, "vault.key")
}

// Set grava ou atualiza uma credencial no Vault cifrado.
func (v *Vault) Set(skillSlug string, id int, value string) error {
	skillSlug = strings.ToLower(strings.TrimSpace(skillSlug))
	if skillSlug == "" || id <= 0 {
		return errors.New("skillSlug e id positivo são obrigatórios")
	}
	if value == "" {
		return v.Delete(skillSlug, id)
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if err := v.loadLocked(); err != nil {
		return err
	}
	if v.data[skillSlug] == nil {
		v.data[skillSlug] = make(map[int]Entry)
	}
	v.data[skillSlug][id] = Entry{
		Value:     value,
		UpdatedAt: time.Now().UTC(),
	}
	return v.saveLocked()
}

// Delete remove uma credencial do Vault.
func (v *Vault) Delete(skillSlug string, id int) error {
	skillSlug = strings.ToLower(strings.TrimSpace(skillSlug))
	if skillSlug == "" || id <= 0 {
		return nil
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if err := v.loadLocked(); err != nil {
		return err
	}
	if m, ok := v.data[skillSlug]; ok {
		delete(m, id)
		if len(m) == 0 {
			delete(v.data, skillSlug)
		}
		return v.saveLocked()
	}
	return nil
}

// StatusMap retorna o estado de configuração (sem valores!) para a UI.
func (v *Vault) StatusMap() map[string]map[int]EntryStatus {
	v.mu.Lock()
	defer v.mu.Unlock()

	if err := v.loadLocked(); err != nil {
		return map[string]map[int]EntryStatus{}
	}
	out := make(map[string]map[int]EntryStatus, len(v.data))
	for slug, items := range v.data {
		sub := make(map[int]EntryStatus, len(items))
		for id, entry := range items {
			ts := entry.UpdatedAt
			sub[id] = EntryStatus{
				Configured: entry.Value != "",
				UpdatedAt:  &ts,
			}
		}
		out[slug] = sub
	}
	return out
}

// Get retorna o segredo de uma skill/id (uso exclusivo interno na execução).
func (v *Vault) Get(skillSlug string, id int) (string, bool, error) {
	skillSlug = strings.ToLower(strings.TrimSpace(skillSlug))
	v.mu.Lock()
	defer v.mu.Unlock()

	if err := v.loadLocked(); err != nil {
		return "", false, err
	}
	if m, ok := v.data[skillSlug]; ok {
		if e, ok2 := m[id]; ok2 && e.Value != "" {
			return e.Value, true, nil
		}
	}
	return "", false, nil
}

// NormalizeSkillContent reescreve placeholders numerados curtos ({{VAULT:1}} /
// {{SECRET_1}}) para a forma qualificada ({{VAULT:<skillSlug>:1}}) quando o
// modelo lê um SKILL.md, eliminando colisão entre skills sem expor segredos.
func NormalizeSkillContent(skillSlug string, content string) string {
	skillSlug = strings.ToLower(strings.TrimSpace(skillSlug))
	if skillSlug == "" || !strings.Contains(content, "{{") {
		return content
	}
	return placeholderRe.ReplaceAllStringFunc(content, func(match string) string {
		sub := placeholderRe.FindStringSubmatch(match)
		if len(sub) < 4 {
			return match
		}
		explicitSlug := sub[1]
		idStr := sub[2]
		if idStr == "" {
			idStr = sub[3]
		}
		if explicitSlug != "" {
			return match
		}
		return fmt.Sprintf("{{VAULT:%s:%s}}", skillSlug, idStr)
	})
}

// ContainsPlaceholder informa se um texto contém ao menos um token do Vault.
func ContainsPlaceholder(s string) bool {
	return strings.Contains(s, "{{") && placeholderRe.MatchString(s)
}

// ExtractRefs retorna as referências (skillSlug, id) encontradas no texto.
func ExtractRefs(s string) []struct {
	SkillSlug string
	ID        int
} {
	if !strings.Contains(s, "{{") {
		return nil
	}
	matches := placeholderRe.FindAllStringSubmatch(s, -1)
	if len(matches) == 0 {
		return nil
	}
	var out []struct {
		SkillSlug string
		ID        int
	}
	for _, m := range matches {
		idStr := m[2]
		if idStr == "" {
			idStr = m[3]
		}
		id, err := strconv.Atoi(idStr)
		if err != nil || id <= 0 {
			continue
		}
		out = append(out, struct {
			SkillSlug string
			ID        int
		}{SkillSlug: strings.ToLower(m[1]), ID: id})
	}
	return out
}

// ResolveString substitui placeholders em texto usando opcionalmente um catálogo
// de especificações (skillSlug -> id -> SecretSpec) para validar allowed_domains
// quando targetURL é informado.
func (v *Vault) ResolveString(
	input string,
	specs map[string]map[int]SecretSpec,
	targetURL string,
	jsonEscape bool,
) (string, []ResolvedSecret, error) {
	if !ContainsPlaceholder(input) {
		return input, nil, nil
	}

	v.mu.Lock()
	err := v.loadLocked()
	// Copia ponteiro do mapa só após loadLocked; manteremos acesso protegido abaixo.
	if err != nil {
		v.mu.Unlock()
		return "", nil, err
	}

	var used []ResolvedSecret
	var resolveErr error

	out := placeholderRe.ReplaceAllStringFunc(input, func(match string) string {
		if resolveErr != nil {
			return match
		}
		sub := placeholderRe.FindStringSubmatch(match)
		if len(sub) < 4 {
			return match
		}
		slug := strings.ToLower(strings.TrimSpace(sub[1]))
		idStr := sub[2]
		if idStr == "" {
			idStr = sub[3]
		}
		id, _ := strconv.Atoi(idStr)
		if id <= 0 {
			return match
		}

		// Se veio sem slug explícito ({{VAULT:1}}), tenta achar de forma não ambígua.
		if slug == "" {
			var foundSlug string
			var foundCount int
			for candSlug, entries := range v.data {
				if e, ok := entries[id]; ok && e.Value != "" {
					foundSlug = candSlug
					foundCount++
				}
			}
			if foundCount == 0 {
				resolveErr = fmt.Errorf("%w: credencial #%d não preenchida no Vault", ErrSecretMissing, id)
				return match
			}
			if foundCount > 1 {
				resolveErr = fmt.Errorf("%w: placeholder # %d é ambíguo entre várias skills; use {{VAULT:<skill>:%d}}", ErrSecretMissing, id, id)
				return match
			}
			slug = foundSlug
		}

		entry, ok := v.data[slug][id]
		if !ok || entry.Value == "" {
			label := fmt.Sprintf("#%d da skill '%s'", id, slug)
			if sm, ok2 := specs[slug]; ok2 {
				if sp, ok3 := sm[id]; ok3 && sp.Label != "" {
					label = fmt.Sprintf("%q (%s)", sp.Label, slug)
				}
			}
			resolveErr = fmt.Errorf("%w: %s — preencha em Configurações → Skills", ErrSecretMissing, label)
			return match
		}

		var allowedDomains []string
		if sm, ok2 := specs[slug]; ok2 {
			if sp, ok3 := sm[id]; ok3 {
				allowedDomains = sp.AllowedDomains
			}
		}
		if len(allowedDomains) > 0 {
			if strings.TrimSpace(targetURL) == "" {
				resolveErr = fmt.Errorf("%w: domínio atual desconhecido para credencial %d de '%s'", ErrDomainForbidden, id, slug)
				return match
			}
			if !DomainAllowed(targetURL, allowedDomains) {
				resolveErr = fmt.Errorf("%w: %s não está em %v", ErrDomainForbidden, targetURL, allowedDomains)
				return match
			}
		}

		used = append(used, ResolvedSecret{
			SkillSlug:      slug,
			ID:             id,
			Value:          entry.Value,
			AllowedDomains: allowedDomains,
		})

		if jsonEscape {
			b, _ := json.Marshal(entry.Value)
			if len(b) >= 2 {
				return string(b[1 : len(b)-1])
			}
		}
		return entry.Value
	})

	v.mu.Unlock()
	if resolveErr != nil {
		return "", nil, resolveErr
	}
	return out, used, nil
}

// Redact mascara valores secretos resolvidos em saídas e erros antes de devolver ao LLM.
func Redact(text string, secrets []ResolvedSecret) string {
	if text == "" || len(secrets) == 0 {
		return text
	}
	out := text
	for _, s := range secrets {
		if len(s.Value) >= 3 {
			out = strings.ReplaceAll(out, s.Value, "[REDACTED]")
		}
	}
	return out
}

// DomainAllowed verifica se a URL pertence a algum domínio autorizado (exato ou subdomínio).
func DomainAllowed(rawURL string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return false
	}
	for _, rawRule := range allowed {
		rule := strings.ToLower(strings.TrimSpace(rawRule))
		rule = strings.TrimPrefix(rule, "*.")
		if rule == "" {
			continue
		}
		if host == rule || strings.HasSuffix(host, "."+rule) {
			return true
		}
	}
	return false
}

func (v *Vault) ensureKeyLocked() ([]byte, error) {
	if len(v.key) == 32 {
		return v.key, nil
	}
	kp := v.keyPath()
	if kp == "" {
		return nil, errors.New("diretório do Vault indisponível")
	}
	if raw, err := os.ReadFile(kp); err == nil {
		decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if decErr == nil && len(decoded) == 32 {
			v.key = decoded
			return v.key, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(kp), 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(key)
	tmp := kp + ".tmp"
	if err := os.WriteFile(tmp, []byte(enc+"\n"), 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, kp); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	v.key = key
	return v.key, nil
}

func (v *Vault) loadLocked() error {
	if v.data == nil {
		v.data = make(map[string]map[int]Entry)
	}
	vp := v.vaultPath()
	if vp == "" {
		return nil
	}
	blob, err := os.ReadFile(vp)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(blob) == 0 {
		return nil
	}

	key, err := v.ensureKeyLocked()
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	if len(blob) < gcm.NonceSize() {
		return errors.New("arquivo vault.enc corrompido")
	}
	nonce, ciphertext := blob[:gcm.NonceSize()], blob[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return fmt.Errorf("falha ao decifrar Vault: %w", err)
	}
	var parsed map[string]map[int]Entry
	if err := json.Unmarshal(plain, &parsed); err != nil {
		return err
	}
	if parsed == nil {
		parsed = make(map[string]map[int]Entry)
	}
	v.data = parsed
	return nil
}

func (v *Vault) saveLocked() error {
	vp := v.vaultPath()
	if vp == "" {
		return nil
	}
	key, err := v.ensureKeyLocked()
	if err != nil {
		return err
	}
	plain, err := json.Marshal(v.data)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	sealed := gcm.Seal(nonce, nonce, plain, nil)

	if err := os.MkdirAll(filepath.Dir(vp), 0o700); err != nil {
		return err
	}
	tmp := vp + ".tmp"
	if err := os.WriteFile(tmp, sealed, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, vp)
}
