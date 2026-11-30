package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/edsonmsantos/browser-bridge/approval"
	"github.com/edsonmsantos/browser-bridge/cachestore"
)

type RESTHandler struct {
	Token         string
	Version       string
	Cache         *cachestore.CacheManager
	Approvals     *approval.Manager
	GetBridgeInfo func() BridgeInfo
	mux           *http.ServeMux
}

func NewRESTHandler(
	token string,
	version string,
	cache *cachestore.CacheManager,
	approvals *approval.Manager,
	getBridgeInfo func() BridgeInfo,
) *RESTHandler {
	h := &RESTHandler{
		Token:         token,
		Version:       version,
		Cache:         cache,
		Approvals:     approvals,
		GetBridgeInfo: getBridgeInfo,
		mux:           http.NewServeMux(),
	}

	h.routes()
	return h
}

func (h *RESTHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Garante que SEMPRE sem header CORS *
	w.Header().Del("Access-Control-Allow-Origin")

	// Rotas sob /api/ exigem autenticação obrigatória via Bearer ou ?token=
	if strings.HasPrefix(r.URL.Path, "/api/") {
		if !h.authenticate(r) {
			http.Error(w, "token inválido ou ausente", http.StatusUnauthorized)
			return
		}
	}

	h.mux.ServeHTTP(w, r)
}

func (h *RESTHandler) authenticate(r *http.Request) bool {
	if qToken := r.URL.Query().Get("token"); qToken != "" {
		return qToken == h.Token
	}

	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		token := strings.TrimPrefix(auth, "Bearer ")
		return token == h.Token
	}

	return false
}

func (h *RESTHandler) routes() {
	h.mux.HandleFunc("/api/stats", h.handleStats)
	h.mux.HandleFunc("/api/query", h.handleQuery)
	h.mux.HandleFunc("/api/entry", h.handleEntry)
	h.mux.HandleFunc("/api/image", h.handleImage)
	h.mux.HandleFunc("/api/delete", h.handleDelete)
	h.mux.HandleFunc("/api/clean-expired", h.handleCleanExpired)
	h.mux.HandleFunc("/api/clear-all", h.handleClearAll)
	h.mux.HandleFunc("/api/status", h.handleStatus)
	h.mux.HandleFunc("/api/approvals", h.handleApprovals)
	h.mux.HandleFunc("/api/approvals/", h.handleApprovalAction)

	// Dashboard
	h.mux.HandleFunc("/", h.handleDashboard)
	h.mux.HandleFunc("/cache", h.handleDashboard)
	h.mux.HandleFunc("/index.html", h.handleDashboard)
}

func (h *RESTHandler) handleStats(w http.ResponseWriter, r *http.Request) {
	if h.Cache == nil {
		http.Error(w, "cache não disponível", http.StatusServiceUnavailable)
		return
	}
	stats, err := h.Cache.Stats()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(stats)
}

func (h *RESTHandler) handleQuery(w http.ResponseWriter, r *http.Request) {
	if h.Cache == nil {
		http.Error(w, "cache não disponível", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query().Get("query")
	if q == "" {
		q = r.URL.Query().Get("q")
	}
	if q == "" {
		q = r.URL.Query().Get("url")
	}
	domain := r.URL.Query().Get("domain")
	cType := r.URL.Query().Get("contentType")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	entries, err := h.Cache.Query(cachestore.QueryOpts{
		Query:       q,
		Domain:      domain,
		ContentType: cType,
		Limit:       limit,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if entries == nil {
		entries = []cachestore.CacheEntry{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(entries)
}

func (h *RESTHandler) handleEntry(w http.ResponseWriter, r *http.Request) {
	if h.Cache == nil {
		http.Error(w, "cache não disponível", http.StatusServiceUnavailable)
		return
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if id <= 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "id required"})
		return
	}

	includeImg := r.URL.Query().Get("includeImage") == "true"
	detail, err := h.Cache.GetByID(id, includeImg)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if detail == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "not found"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(detail)
}

func (h *RESTHandler) handleImage(w http.ResponseWriter, r *http.Request) {
	if h.Cache == nil {
		http.NotFound(w, r)
		return
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if id <= 0 {
		http.Error(w, "id required", http.StatusBadRequest)
		return
	}

	fullPath, exists := h.Cache.ImagePath(id)
	if !exists {
		http.NotFound(w, r)
		return
	}

	// Detecta mime por magic bytes
	mime := "image/png"
	f, err := os.Open(fullPath)
	if err == nil {
		hdr := make([]byte, 4)
		if n, _ := f.Read(hdr); n >= 3 {
			if hdr[0] == 0xFF && hdr[1] == 0xD8 && hdr[2] == 0xFF {
				mime = "image/jpeg"
			} else if n >= 4 && hdr[0] == 0x89 && hdr[1] == 0x50 && hdr[2] == 0x4E && hdr[3] == 0x47 {
				mime = "image/png"
			} else if n >= 4 && hdr[0] == 0x52 && hdr[1] == 0x49 && hdr[2] == 0x46 && hdr[3] == 0x46 {
				mime = "image/webp"
			}
		}
		_ = f.Close()
	}

	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, fullPath)
}

func (h *RESTHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if id <= 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "id required"})
		return
	}

	deleted, err := h.Cache.DeleteByID(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "deleted": deleted})
}

func (h *RESTHandler) handleCleanExpired(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cleaned, err := h.Cache.CleanExpired()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "cleaned": cleaned})
}

func (h *RESTHandler) handleClearAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	entries, files, err := h.Cache.ClearAll()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":             true,
		"deletedEntries": entries,
		"deletedFiles":   files,
	})
}

func (h *RESTHandler) handleStatus(w http.ResponseWriter, r *http.Request) {
	var info BridgeInfo
	if h.GetBridgeInfo != nil {
		info = h.GetBridgeInfo()
	}

	approvalsPending := 0
	if h.Approvals != nil {
		approvalsPending = h.Approvals.PendingCount()
	}

	resp := map[string]any{
		"mode":               info.Mode,
		"extensionConnected": info.ExtensionConnected,
		"port":               info.Port,
		"version":            h.Version,
		"approvalsPending":   approvalsPending,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *RESTHandler) handleApprovals(w http.ResponseWriter, r *http.Request) {
	if h.Approvals == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]any{})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h.Approvals.ListPending())
}

func (h *RESTHandler) handleApprovalAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/approvals/")
	id := strings.TrimSpace(path)
	if id == "" {
		http.Error(w, "id required", http.StatusBadRequest)
		return
	}

	var reqBody struct {
		Approve bool `json:"approve"`
	}
	if r.Body != nil {
		bodyBytes, _ := io.ReadAll(r.Body)
		if len(bodyBytes) > 0 {
			_ = json.Unmarshal(bodyBytes, &reqBody)
		}
	}
	if r.URL.Query().Get("approve") == "true" {
		reqBody.Approve = true
	}

	resolved := false
	if h.Approvals != nil {
		resolved = h.Approvals.Resolve(id, reqBody.Approve)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":       true,
		"resolved": resolved,
	})
}

func (h *RESTHandler) handleDashboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(RenderDashboardHTML(h.Token)))
}
