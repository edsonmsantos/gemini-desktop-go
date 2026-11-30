package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ─── semver ───────────────────────────────────────────────────────────────────

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.2.3", "1.2.3", 0},
		{"1.2.4", "1.2.3", 1},
		{"1.3.0", "1.2.9", 1},
		{"2.0.0", "1.99.99", 1},
		{"1.2.3", "1.2.4", -1},
		{"1.2.10", "1.2.9", 1},
		{"v1.2.3", "1.2.3", 0},
		{"1.2.3-beta.1", "1.2.3", -1},
		{"1.2.4-rc1", "1.2.3", 1},
		{"1.2", "1.2.0", 0},
		{"abc", "1.0.0", -1},
		{"1.0.0", "abc", 1},
		{"abc", "xyz", 0},
		{"", "1.0.0", -1},
	}
	for _, c := range cases {
		if got := CompareSemver(c.a, c.b); got != c.want {
			t.Errorf("CompareSemver(%q, %q) = %d; want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestParseSemver(t *testing.T) {
	if m, n, p, ok := ParseSemver("v2.13.7+build.9"); !ok || m != 2 || n != 13 || p != 7 {
		t.Errorf("ParseSemver v2.13.7+build.9 = %d,%d,%d,%v", m, n, p, ok)
	}
	if _, _, _, ok := ParseSemver("1.2.3.4"); ok {
		t.Error("ParseSemver(1.2.3.4) deveria ser inválido")
	}
	if _, _, _, ok := ParseSemver("a.b.c"); ok {
		t.Error("ParseSemver(a.b.c) deveria ser inválido")
	}
	if _, _, _, ok := ParseSemver(""); ok {
		t.Error("ParseSemver(\"\") deveria ser inválido")
	}
}

// ─── CheckUpdate ──────────────────────────────────────────────────────────────

func manifestServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "app=geminidesktop") ||
			!strings.Contains(r.URL.RawQuery, "os="+runtime.GOOS) ||
			!strings.Contains(r.URL.RawQuery, "arch="+runtime.GOARCH) {
			t.Errorf("query inesperada: %s", r.URL.RawQuery)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestCheckUpdate_ManifestNovo(t *testing.T) {
	ts := manifestServer(t, http.StatusOK,
		`{"version":"9.9.9","url":"/api/download/7","sha256":"ABCDEF","size":1234,"notes":"nota","releasedAt":"2026-11-29","upToDate":false}`)
	info, err := CheckUpdate(context.Background(), ts.URL, "0.4.1")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if info == nil {
		t.Fatal("info nil; esperava atualização 9.9.9")
	}
	if info.Version != "9.9.9" || info.SHA256 != "ABCDEF" || info.Size != 1234 {
		t.Errorf("info inesperada: %+v", info)
	}
	if info.URL != ts.URL+"/api/download/7" {
		t.Errorf("URL relativa não resolvida contra base: %s", info.URL)
	}
}

func TestCheckUpdate_SemAtualizacao(t *testing.T) {
	for name, body := range map[string]string{
		"upToDate":     `{"upToDate":true}`,
		"versão igual": `{"version":"0.4.1","url":"/d","sha256":"x","upToDate":false}`,
		"versão menor": `{"version":"0.4.0","url":"/d","sha256":"x","upToDate":false}`,
		"vazio":        `{}`,
	} {
		ts := manifestServer(t, http.StatusOK, body)
		info, err := CheckUpdate(context.Background(), ts.URL, "0.4.1")
		if err != nil || info != nil {
			t.Errorf("%s: info=%v err=%v; esperava nil,nil", name, info, err)
		}
	}
}

func TestCheckUpdate_ErrosIgnoraveis(t *testing.T) {
	ts := manifestServer(t, http.StatusInternalServerError, `{"error":"boom"}`)
	if info, err := CheckUpdate(context.Background(), ts.URL, "0.4.1"); err == nil || info != nil {
		t.Errorf("500 deveria retornar erro; info=%v err=%v", info, err)
	}
	ts2 := manifestServer(t, http.StatusOK, `isto não é json`)
	if info, err := CheckUpdate(context.Background(), ts2.URL, "0.4.1"); err == nil || info != nil {
		t.Errorf("JSON inválido deveria retornar erro; info=%v err=%v", info, err)
	}
	if info, err := CheckUpdate(context.Background(), "", "0.4.1"); info != nil || err != nil {
		t.Errorf("baseURL vazio deveria ser no-op; info=%v err=%v", info, err)
	}
}

func TestResolveBaseURL(t *testing.T) {
	t.Setenv("GEMINI_DESKTOP_UPDATE_URL", "http://env-override")
	if got := ResolveBaseURL("http://config"); got != "http://env-override" {
		t.Errorf("env deveria ter precedência; got %q", got)
	}
	t.Setenv("GEMINI_DESKTOP_UPDATE_URL", "")
	if got := ResolveBaseURL("http://config"); got != "http://config" {
		t.Errorf("config deveria ser usada; got %q", got)
	}
	if got := ResolveBaseURL(""); got != "" {
		t.Errorf("sem config deveria ser vazio; got %q", got)
	}
}

// ─── DownloadUpdate ───────────────────────────────────────────────────────────

// elfPayload devolve conteúdo com magic bytes válidos para o SO atual.
func elfPayload(t *testing.T, size int) []byte {
	t.Helper()
	var payload []byte
	switch runtime.GOOS {
	case "windows":
		payload = []byte("MZ")
	case "linux":
		payload = []byte{0x7f, 'E', 'L', 'F'}
	default:
		payload = []byte{0x01, 0x02, 0x03, 0x04}
	}
	for len(payload) < size {
		payload = append(payload, byte(len(payload)%251))
	}
	return payload[:size]
}

func sum256(t *testing.T, data []byte) string {
	t.Helper()
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func downloadServer(t *testing.T, payload []byte) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestDownloadUpdate_Sucesso(t *testing.T) {
	payload := elfPayload(t, 4096)
	ts := downloadServer(t, payload)
	destDir := t.TempDir()
	info := &UpdateInfo{Version: "0.5.0", URL: ts.URL, SHA256: sum256(t, payload), Size: int64(len(payload))}

	path, err := DownloadUpdate(context.Background(), info, destDir)
	if err != nil {
		t.Fatalf("download falhou: %v", err)
	}
	if !strings.HasSuffix(path, ".new") || !strings.Contains(path, "0.5.0") {
		t.Errorf("caminho inesperado: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(payload) {
		t.Errorf("conteúdo divergente ou arquivo ausente: %v", err)
	}
	if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
		t.Error("arquivo .part deveria ter sido renomeado")
	}
}

func TestDownloadUpdate_CacheHit(t *testing.T) {
	payload := elfPayload(t, 4096)
	ts := downloadServer(t, payload)
	destDir := t.TempDir()
	info := &UpdateInfo{Version: "0.5.0", URL: ts.URL, SHA256: sum256(t, payload), Size: int64(len(payload))}

	// Primeiro download
	path1, err := DownloadUpdate(context.Background(), info, destDir)
	if err != nil {
		t.Fatalf("primeiro download falhou: %v", err)
	}

	// Fecha o servidor para garantir que a segunda chamada NÃO tente baixar via HTTP
	ts.Close()
	info.URL = "http://127.0.0.1:1" // URL inválida

	path2, err := DownloadUpdate(context.Background(), info, destDir)
	if err != nil {
		t.Fatalf("cache hit falhou: %v", err)
	}
	if path1 != path2 {
		t.Errorf("esperava mesmo caminho de cache: got %s, want %s", path2, path1)
	}
}

func TestDownloadUpdate_HashDivergente(t *testing.T) {
	payload := elfPayload(t, 1024)
	ts := downloadServer(t, payload)
	destDir := t.TempDir()
	info := &UpdateInfo{Version: "0.5.0", URL: ts.URL, SHA256: strings.Repeat("ab", 32), Size: int64(len(payload))}

	_, err := DownloadUpdate(context.Background(), info, destDir)
	if err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("esperava erro de hash; got %v", err)
	}
	entries, _ := os.ReadDir(destDir)
	if len(entries) != 0 {
		t.Errorf("destDir deveria estar vazio após falha; got %v", entries)
	}
}

func TestDownloadUpdate_TamanhoEMagic(t *testing.T) {
	payload := elfPayload(t, 512)
	ts := downloadServer(t, payload)
	destDir := t.TempDir()

	// tamanho divergente
	info := &UpdateInfo{Version: "0.5.0", URL: ts.URL, SHA256: sum256(t, payload), Size: int64(len(payload) + 10)}
	if _, err := DownloadUpdate(context.Background(), info, destDir); err == nil || !strings.Contains(err.Error(), "tamanho") {
		t.Fatalf("esperava erro de tamanho; got %v", err)
	}

	// magic bytes inválido (payload sem assinatura de executável)
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		bad := []byte("<html>proxy</html>")
		tsBad := downloadServer(t, bad)
		info2 := &UpdateInfo{Version: "0.5.1", URL: tsBad.URL, SHA256: sum256(t, bad), Size: int64(len(bad))}
		if _, err := DownloadUpdate(context.Background(), info2, destDir); err == nil || !strings.Contains(err.Error(), "executável") {
			t.Fatalf("esperava erro de magic bytes; got %v", err)
		}
	}
}

func TestDownloadUpdate_LimpaResiduos(t *testing.T) {
	payload := elfPayload(t, 256)
	ts := downloadServer(t, payload)
	destDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(destDir, "geminidesktop-go-0.3.0-linux-amd64.new"), []byte("old"), 0o644)
	_ = os.WriteFile(filepath.Join(destDir, "geminidesktop-go-0.3.0-linux-amd64.new.part"), []byte("old"), 0o644)

	info := &UpdateInfo{Version: "0.5.0", URL: ts.URL, SHA256: sum256(t, payload), Size: int64(len(payload))}
	if _, err := DownloadUpdate(context.Background(), info, destDir); err != nil {
		t.Fatalf("download falhou: %v", err)
	}
	for _, name := range []string{"geminidesktop-go-0.3.0-linux-amd64.new", "geminidesktop-go-0.3.0-linux-amd64.new.part"} {
		if _, err := os.Stat(filepath.Join(destDir, name)); !os.IsNotExist(err) {
			t.Errorf("arquivo residual %s deveria ter sido removido", name)
		}
	}
}

func TestDownloadUpdate_PathTraversalRejeitado(t *testing.T) {
	destDir := t.TempDir()
	maliciousVersions := []string{
		"../../etc/cron.d",
		"0.5.0/../../bin",
		"0.5.0\\..\\..\\bin",
		"0.5.0+build/../../evil",
	}

	for _, v := range maliciousVersions {
		info := &UpdateInfo{
			Version: v,
			URL:     "http://example.com/fake",
			SHA256:  strings.Repeat("a", 64),
		}
		_, err := DownloadUpdate(context.Background(), info, destDir)
		if err == nil {
			t.Errorf("esperava erro ao tentar baixar versão com traversal %q", v)
		}
	}
}

// ─── apply (swap com rollback) ────────────────────────────────────────────────

func tempPaths(t *testing.T, selfContent string) applyPaths {
	t.Helper()
	dir := t.TempDir()
	self := filepath.Join(dir, "geminidesktop-go")
	if err := os.WriteFile(self, []byte(selfContent), 0o755); err != nil {
		t.Fatal(err)
	}
	return applyPaths{
		self:     self,
		marker:   filepath.Join(dir, "update-in-progress.json"),
		errorLog: filepath.Join(dir, "last-update-error.txt"),
	}
}

func newBinFor(t *testing.T, p applyPaths, content string) string {
	t.Helper()
	pth := p.self + ".novo"
	if err := os.WriteFile(pth, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return pth
}

// fakeSpawn executa um script sh real e devolve canal de término.
func fakeSpawn(script string) spawnFn {
	return func(path string) (childProcess, error) {
		cmd := exec.Command("sh", "-c", script)
		if err := cmd.Start(); err != nil {
			return childProcess{}, err
		}
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		return childProcess{pid: cmd.Process.Pid, done: done}, nil
	}
}

func fakeSpawnError() spawnFn {
	return func(path string) (childProcess, error) {
		return childProcess{}, errors.New("spawn simulado falhou")
	}
}

func killChild(t *testing.T, c childProcess) {
	t.Helper()
	if c.pid > 0 {
		_ = syscall.Kill(c.pid, syscall.SIGKILL)
		select {
		case <-c.done:
		case <-time.After(2 * time.Second):
		}
	}
}

func TestRunApply_Sucesso(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("teste usa sinal unix")
	}
	oldContent, newContent := "binario-antigo", "binario-novo"
	p := tempPaths(t, oldContent)
	newBin := newBinFor(t, p, newContent)

	// pid antigo real que encerra em 200ms (reapado para não virar zumbi)
	cmd := exec.Command("sleep", "0.2")
	if err := cmd.Start(); err != nil {
		t.Skipf("sleep indisponível: %v", err)
	}
	oldPid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()

	spawn := fakeSpawn("sleep 30")

	// roda com orçamentos curtos
	var child childProcess
	spawnWrap := func(path string) (childProcess, error) {
		c, err := spawn(path)
		child = c
		return c, err
	}
	err := runApply(p, oldPid, newBin, spawnWrap, 10*time.Second, 500*time.Millisecond)
	if err != nil {
		t.Fatalf("runApply falhou: %v", err)
	}

	data, _ := os.ReadFile(p.self)
	if string(data) != newContent {
		t.Errorf("self não foi substituído pelo novo binário")
	}
	if _, err := os.Stat(p.backup()); !os.IsNotExist(err) {
		t.Error("backup .old deveria ter sido removido após sucesso")
	}
	if _, err := os.Stat(p.marker); !os.IsNotExist(err) {
		t.Error("marker deveria ter sido removido após sucesso")
	}
	killChild(t, child)
}

func TestRunApply_RollbackSwapFalha(t *testing.T) {
	oldContent := "binario-antigo"
	p := tempPaths(t, oldContent)

	err := runApply(p, 999999999, p.self+"-inexistente", fakeSpawn("sleep 30"), 2*time.Second, 500*time.Millisecond)
	if err == nil {
		t.Fatal("esperava erro com binário novo inválido")
	}
	data, _ := os.ReadFile(p.self)
	if string(data) != oldContent {
		t.Error("self não deveria ter sido tocado quando o novo binário é inválido")
	}
	if _, err := os.Stat(p.backup()); !os.IsNotExist(err) {
		t.Error("backup não deveria existir após falha antecipada")
	}
	if _, err := os.Stat(p.marker); !os.IsNotExist(err) {
		t.Error("marker deveria ter sido removido")
	}
}

func TestRunApply_RestauraQuandoNovoMorre(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("teste usa sh/sinal unix")
	}
	oldContent, newContent := "binario-antigo", "binario-quebrado"
	p := tempPaths(t, oldContent)
	newBin := newBinFor(t, p, newContent)

	var child childProcess
	spawnWrap := func(path string) (childProcess, error) {
		c, err := fakeSpawn("sleep 0.2")(path) // morre em 200ms < supervisão
		child = c
		return c, err
	}
	err := runApply(p, 999999999, newBin, spawnWrap, 2*time.Second, 1*time.Second)
	if err == nil {
		t.Fatal("esperava erro quando o novo binário morre cedo")
	}

	data, _ := os.ReadFile(p.self)
	if string(data) != oldContent {
		t.Errorf("versão antiga deveria ter sido restaurada; conteúdo atual: %q", string(data))
	}
	// binário quebrado deve ter sido preservado para diagnóstico
	matches, _ := filepath.Glob(p.self + ".broken-*")
	if len(matches) == 0 {
		t.Error("cópia .broken-* do binário quebrado deveria existir")
	}
	if _, err := os.Stat(p.marker); !os.IsNotExist(err) {
		t.Error("marker deveria ter sido removido após rollback")
	}
	killChild(t, child)
}

func TestRunApply_RestauraQuandoSpawnFalha(t *testing.T) {
	oldContent, newContent := "binario-antigo", "binario-novo"
	p := tempPaths(t, oldContent)
	newBin := newBinFor(t, p, newContent)

	err := runApply(p, 999999999, newBin, fakeSpawnError(), 2*time.Second, 500*time.Millisecond)
	if err == nil {
		t.Fatal("esperava erro quando spawn falha")
	}
	data, _ := os.ReadFile(p.self)
	if string(data) != oldContent {
		t.Error("versão antiga deveria ter sido restaurada quando spawn falha")
	}
}

func TestRecoverInterrupted_Restaura(t *testing.T) {
	oldContent := "binario-antigo"
	dir := t.TempDir()
	self := filepath.Join(dir, "geminidesktop-go")
	backup := self + ".old"
	if err := os.WriteFile(backup, []byte(oldContent), 0o755); err != nil {
		t.Fatal(err)
	}
	p := applyPaths{
		self:     self,
		marker:   filepath.Join(dir, "update-in-progress.json"),
		errorLog: filepath.Join(dir, "last-update-error.txt"),
	}
	if err := writeMarker(p, 123, self+".novo"); err != nil {
		t.Fatal(err)
	}
	if err := recoverInterrupted(p); err != nil {
		t.Fatalf("recoverInterrupted falhou: %v", err)
	}
	data, _ := os.ReadFile(self)
	if string(data) != oldContent {
		t.Error("self deveria ter sido restaurado do backup")
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Error("backup deveria ter sido consumido na recuperação")
	}
	if _, err := os.Stat(p.marker); !os.IsNotExist(err) {
		t.Error("marker deveria ter sido removido")
	}
}

func TestRecoverInterrupted_SelfExiste(t *testing.T) {
	newContent := "binario-novo"
	p := tempPaths(t, newContent)
	_ = os.WriteFile(p.backup(), []byte("binario-antigo"), 0o644)
	if err := writeMarker(p, 123, p.self+".novo"); err != nil {
		t.Fatal(err)
	}
	if err := recoverInterrupted(p); err != nil {
		t.Fatalf("recoverInterrupted falhou: %v", err)
	}
	data, _ := os.ReadFile(p.self)
	if string(data) != newContent {
		t.Error("versão nova deveria ter permanecido")
	}
	if _, err := os.Stat(p.backup()); !os.IsNotExist(err) {
		t.Error("backup antigo deveria ter sido removido")
	}
	if _, err := os.Stat(p.marker); !os.IsNotExist(err) {
		t.Error("marker deveria ter sido removido")
	}
}

func TestDeleteStaleBackup(t *testing.T) {
	p := tempPaths(t, "atual")
	_ = os.WriteFile(p.backup(), []byte("antigo"), 0o644)
	deleteStaleBackup(p)
	if _, err := os.Stat(p.backup()); !os.IsNotExist(err) {
		t.Error("backup deveria ter sido removido")
	}
}

// ─── CLI helper ───────────────────────────────────────────────────────────────

func TestParseApplyArgs(t *testing.T) {
	pid, newBin, ok := ParseApplyArgs([]string{
		"geminidesktop-go", "--update-apply", "--update-pid", "4242", "--update-new", "/tmp/x.new",
	})
	if !ok || pid != 4242 || newBin != "/tmp/x.new" {
		t.Errorf("ParseApplyArgs = %d, %q, %v", pid, newBin, ok)
	}
	if _, _, ok := ParseApplyArgs([]string{"app", "--outro-flag"}); ok {
		t.Error("args comuns não deveriam ativar o modo helper")
	}
}

func TestSpawnApplyAndQuit_Validacao(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "app")
	_ = os.WriteFile(self, []byte("app"), 0o755)
	if err := SpawnApplyAndQuit(self, filepath.Join(dir, "nao-existe")); err == nil {
		t.Error("esperava erro com binário novo inexistente")
	}
	if err := SpawnApplyAndQuit(filepath.Join(dir, "nao-existe"), self); err == nil {
		t.Error("esperava erro com executável atual inexistente")
	}
}

// ─── E2E Integration com Backend PHP Real ─────────────────────────────────────

func TestUpdater_E2E_WithPHPBackend(t *testing.T) {
	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php CLI não disponível; pulando teste E2E com backend real")
	}

	tmpDir := t.TempDir()
	backendDir, err := filepath.Abs("../../updates-backend")
	if err != nil {
		t.Fatalf("erro ao resolver caminho do backend: %v", err)
	}

	token := "e2e-token-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	cfgContent := fmt.Sprintf(`<?php
return [
    'token' => '%s',
    'data_dir' => '%s/data',
    'db_path' => '%s/data/updates.db',
];
`, token, tmpDir, tmpDir)

	cfgPath := filepath.Join(backendDir, "config.php")
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0644); err != nil {
		t.Fatalf("falha ao gravar config temporária: %v", err)
	}
	defer os.Remove(cfgPath)

	port := "8299"
	phpCmd := exec.Command("php", "-S", "127.0.0.1:"+port, "-t", filepath.Join(backendDir, "public"))
	if err := phpCmd.Start(); err != nil {
		t.Fatalf("falha ao iniciar php -S: %v", err)
	}
	defer func() {
		_ = phpCmd.Process.Kill()
		_ = phpCmd.Wait()
	}()

	baseURL := "http://127.0.0.1:" + port

	// Aguarda o servidor escutar
	ready := false
	for i := 0; i < 20; i++ {
		resp, err := http.Get(baseURL + "/api/latest?app=geminidesktop&os=" + runtime.GOOS + "&arch=" + runtime.GOARCH)
		if err == nil && resp.StatusCode == http.StatusOK {
			_ = resp.Body.Close()
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("servidor PHP embutido não iniciou a tempo")
	}

	// 1. CheckUpdate antes de qualquer release -> sem atualização
	ctx := context.Background()
	infoEmpty, err := CheckUpdate(ctx, baseURL, "0.4.1")
	if err != nil {
		t.Fatalf("CheckUpdate retornou erro inesperado: %v", err)
	}
	if infoEmpty != nil {
		t.Fatalf("esperava info nil em banco vazio, obteve: %+v", infoEmpty)
	}

	// 2. Publica um binário fake versão 0.5.0
	fakeBinPath := filepath.Join(tmpDir, "fake-binary")
	var fakeContent []byte
	if runtime.GOOS == "windows" {
		fakeContent = []byte("MZfake-windows-binary-for-e2e")
	} else {
		fakeContent = []byte("\x7fELFfake-linux-binary-for-e2e")
	}
	if err := os.WriteFile(fakeBinPath, fakeContent, 0755); err != nil {
		t.Fatal(err)
	}

	// Faz upload via curl
	pubCmd := exec.Command("curl", "-s", "-f", "-X", "POST", baseURL+"/api/publish",
		"-H", "X-Update-Token: "+token,
		"-F", "app=geminidesktop",
		"-F", "os="+runtime.GOOS,
		"-F", "arch="+runtime.GOARCH,
		"-F", "version=0.5.0",
		"-F", "notes=Notas do release E2E",
		"-F", "file=@"+fakeBinPath,
	)
	out, err := pubCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("falha ao publicar via curl: %v, saída: %s", err, string(out))
	}

	// 3. CheckUpdate com versão 0.4.1 -> deve encontrar 0.5.0
	info, err := CheckUpdate(ctx, baseURL, "0.4.1")
	if err != nil {
		t.Fatalf("CheckUpdate falhou: %v", err)
	}
	if info == nil {
		t.Fatal("esperava atualização para 0.5.0, retornou nil")
	}
	if info.Version != "0.5.0" {
		t.Errorf("esperava versão 0.5.0, obteve %s", info.Version)
	}

	// 4. DownloadUpdate -> baixa, valida hash e magic bytes
	updatesDir := filepath.Join(tmpDir, "downloaded")
	downloadedPath, err := DownloadUpdate(ctx, info, updatesDir)
	if err != nil {
		t.Fatalf("DownloadUpdate falhou: %v", err)
	}

	downloadedBytes, err := os.ReadFile(downloadedPath)
	if err != nil {
		t.Fatalf("falha ao ler binário baixado: %v", err)
	}
	if string(downloadedBytes) != string(fakeContent) {
		t.Errorf("conteúdo baixado divergente: %q vs %q", string(downloadedBytes), string(fakeContent))
	}

	// 5. CheckUpdate com versão 0.5.0 -> deve retornar nil (já atualizado)
	infoUpToDate, err := CheckUpdate(ctx, baseURL, "0.5.0")
	if err != nil {
		t.Fatalf("CheckUpdate falhou ao checar versão igual: %v", err)
	}
	if infoUpToDate != nil {
		t.Errorf("esperava nil quando versão já está na mais recente, obteve: %+v", infoUpToDate)
	}
}

func TestCheckUpdateWithChannel(t *testing.T) {
	var requestedChannel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedChannel = r.URL.Query().Get("channel")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"upToDate": true,
		})
	}))
	defer srv.Close()

	ctx := context.Background()

	// 1. Sem canal -> parâmetro channel deve ser vazio
	_, err := CheckUpdate(ctx, srv.URL, "0.4.1")
	if err != nil {
		t.Fatalf("CheckUpdate falhou: %v", err)
	}
	if requestedChannel != "" {
		t.Errorf("esperava channel vazio, obteve %q", requestedChannel)
	}

	// 2. Com canal "dev" -> parâmetro channel deve ser "dev"
	_, err = CheckUpdateWithChannel(ctx, srv.URL, "0.4.1", "dev")
	if err != nil {
		t.Fatalf("CheckUpdateWithChannel dev falhou: %v", err)
	}
	if requestedChannel != "dev" {
		t.Errorf("esperava channel 'dev', obteve %q", requestedChannel)
	}
}
