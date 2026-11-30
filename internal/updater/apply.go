package updater

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// backupSuffix identifica o binário anterior mantido até confirmar a nova versão.
	backupSuffix = ".old"
	// defaultWaitExitFor é o orçamento para o app antigo encerrar antes do swap.
	defaultWaitExitFor = 30 * time.Second
	// defaultSuperviseFor é o tempo de observação do novo binário antes de
	// remover o backup. Se ele morrer nesse intervalo, a versão antiga volta.
	defaultSuperviseFor = 10 * time.Second
)

// childProcess representa um processo desanexado criado pelo updater.
// done é fechado quando o processo encerra (canal Cross-platform via cmd.Wait).
type childProcess struct {
	pid  int
	done <-chan struct{}
}

// spawnFn cria um processo desanexado executando path (sem argumentos) e
// devolve seu pid + canal de saída. Parametrizável para testes.
type spawnFn func(path string) (childProcess, error)

// applyPaths agrupa os caminhos usados pelo mecanismo de atualização.
// Parametrizável para que os testes rodem em diretórios temporários.
type applyPaths struct {
	self     string // binário em execução (destino do swap)
	marker   string // marcador JSON de atualização em andamento
	errorLog string // log de falhas de atualização
}

func (p applyPaths) backup() string { return p.self + backupSuffix }

func defaultApplyPaths(self string) applyPaths {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.TempDir()
	}
	base := filepath.Join(home, ".geminidesktop")
	return applyPaths{
		self:     self,
		marker:   filepath.Join(base, "update-in-progress.json"),
		errorLog: filepath.Join(base, "last-update-error.txt"),
	}
}

// SelfPath resolve o caminho REAL deste executável (expande symlinks — no
// Linux o app é lançado via ~/.local/bin/geminidesktop-go → ~/.local/share/...).
func SelfPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("falha ao obter executável: %w", err)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		return real, nil
	}
	return filepath.Abs(exe)
}

// updateMarker é o conteúdo do arquivo de marcação que permite recuperar o
// app caso o processo helper morra no meio do swap.
type updateMarker struct {
	OldPID    int       `json:"pid"`
	StartedAt time.Time `json:"startedAt"`
	Self      string    `json:"self"`
	NewBin    string    `json:"newBin"`
}

// SpawnApplyAndQuit prepara a troca do binário: spawna uma instância do
// PRÓPRIO executável em modo helper (--update-apply) desanexada e retorna.
// O caller deve encerrar o processo normalmente (shutdown graceful) logo em
// seguida. O helper espera a saída do app, faz o swap e supervisiona a nova
// versão — com rollback automático em qualquer falha.
func SpawnApplyAndQuit(self, newBin string) error {
	if fi, err := os.Stat(newBin); err != nil || fi.IsDir() {
		return fmt.Errorf("binário novo não encontrado: %s", newBin)
	}
	if _, err := os.Stat(self); err != nil {
		return fmt.Errorf("executável atual não encontrado: %s", self)
	}
	args := []string{
		self,
		"--update-apply",
		"--update-pid", strconv.Itoa(os.Getpid()),
		"--update-new", newBin,
	}
	if _, err := spawnDetached(args[0], args[1:]...); err != nil {
		return fmt.Errorf("falha ao iniciar helper de atualização: %w", err)
	}
	log.Printf("[updater] helper de atualização iniciado; aplicação vai encerrar para aplicar o swap")
	return nil
}

// ParseApplyArgs reconhece os argumentos do modo helper:
// --update-apply --update-pid N --update-new CAMINHO.
func ParseApplyArgs(args []string) (pid int, newBin string, ok bool) {
	for i, a := range args {
		switch a {
		case "--update-apply":
			ok = true
		case "--update-pid":
			if i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1]); err == nil {
					pid = n
				}
			}
		case "--update-new":
			if i+1 < len(args) {
				newBin = args[i+1]
			}
		}
	}
	return pid, newBin, ok
}

// HandleCLIUpdate executa o modo helper caso os argumentos contenham
// --update-apply. Chamado no topo dos DOIS entrypoints (wails e headless),
// antes de qualquer UI/servidor. Retorna true se os argumentos foram tratados
// (o processo deve encerrar em seguida).
func HandleCLIUpdate(args []string) bool {
	oldPid, newBin, ok := ParseApplyArgs(args)
	if !ok {
		return false
	}
	log.Printf("[updater] modo de aplicação de atualização iniciado (pid antigo=%d)", oldPid)
	self, err := SelfPath()
	if err != nil {
		log.Printf("[updater] falha ao resolver executável: %v", err)
		return true
	}
	if err := RunApply(self, oldPid, newBin); err != nil {
		log.Printf("[updater] falha ao aplicar atualização: %v", err)
		appendErrorLog(defaultApplyPaths(self), err)
		// Último recurso: relança o que estiver válido no caminho do app
		// (a versão anterior já foi restaurada pelo rollback de RunApply).
		if _, serr := spawnDetached(self); serr != nil {
			log.Printf("[updater] falha ao relançar o aplicativo: %v", serr)
		}
	}
	return true
}

// RunApply executa o ciclo completo do helper: espera o app antigo sair,
// faz o swap (self→.old, novo→self), relança e supervisiona por 10s.
// Qualquer falha restaura a versão anterior — o usuário nunca fica sem app.
func RunApply(self string, oldPid int, newBin string) error {
	p := defaultApplyPaths(self)
	return runApply(p, oldPid, newBin, spawnSelf, defaultWaitExitFor, defaultSuperviseFor)
}

// spawnSelf adapta spawnDetached à assinatura de spawnFn (relança sem argumentos).
func spawnSelf(path string) (childProcess, error) {
	return spawnDetached(path)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	fi, err := in.Stat()
	if err != nil {
		return err
	}

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode())
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

// atomicMove move src para dst com fallback seguro caso estejam em volumes de disco distintos (EXDEV).
func atomicMove(src, dst string) error {
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	// Fallback para cross-device link (EXDEV)
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	fi, err := in.Stat()
	if err != nil {
		return err
	}

	tmpDst := dst + fmt.Sprintf(".tmp-%d", time.Now().UnixNano())
	out, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpDst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpDst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	in.Close()

	if err := os.Rename(tmpDst, dst); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	_ = os.Remove(src)
	return nil
}

func runApply(p applyPaths, oldPid int, newBin string, spawn spawnFn, waitExitFor, superviseFor time.Duration) error {
	// Validação antecipada: nada é renomeado antes de garantir o novo binário.
	if fi, err := os.Stat(newBin); err != nil || fi.IsDir() || newBin == "" {
		return fmt.Errorf("binário novo inválido: %s", newBin)
	}

	// 1. Espera o app antigo encerrar (no Windows o exe só destrava então).
	if err := waitForProcessExit(p, oldPid, waitExitFor); err != nil {
		appendErrorLog(p, err)
		return err
	}

	if runtime.GOOS == "windows" {
		deadline := time.Now().Add(5 * time.Second)
		swappable := false
		for time.Now().Before(deadline) {
			if canSwapFiles(p.self) {
				swappable = true
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if !swappable {
			log.Printf("[updater] aviso: executável ainda parece bloqueado no Windows após aguardar; prosseguindo com tentativa de swap")
		}
	}

	// 2. Marca a atualização em andamento (permite recuperação em boot futuro).
	// O marker é obrigatório para garantir o fail-safe antes de qualquer alteração no binário.
	if err := writeMarker(p, oldPid, newBin); err != nil {
		err = fmt.Errorf("falha ao gravar marker de segurança: %w", err)
		appendErrorLog(p, err)
		return err
	}

	// 3. Swap:
	// No Unix: cópia prévia para .old + rename atômico do novo sobre o atual.
	// Isso elimina 100% a janela sem 'self' (não há gap no atalho/symlink).
	// No Windows: rename do executável atual para .old e posicionamento do novo.
	if runtime.GOOS != "windows" {
		if err := copyFile(p.self, p.backup()); err != nil {
			_ = os.Remove(p.marker)
			err = fmt.Errorf("falha ao criar cópia de backup do executável: %w", err)
			appendErrorLog(p, err)
			return err
		}
		if err := atomicMove(newBin, p.self); err != nil {
			_ = os.Remove(p.backup())
			_ = os.Remove(p.marker)
			err = fmt.Errorf("falha ao substituir executável atual: %w", err)
			appendErrorLog(p, err)
			return err
		}
		_ = os.Chmod(p.self, 0o755)
	} else {
		if err := os.Rename(p.self, p.backup()); err != nil {
			_ = os.Remove(p.marker)
			err = fmt.Errorf("falha ao mover binário atual para backup: %w", err)
			appendErrorLog(p, err)
			return err
		}
		if err := atomicMove(newBin, p.self); err != nil {
			// Rollback imediato no Windows
			if rbErr := os.Rename(p.backup(), p.self); rbErr != nil {
				appendErrorLog(p, fmt.Errorf("CRÍTICO: rollback falhou (%v); backup permanece em %s", rbErr, p.backup()))
			}
			_ = os.Remove(p.marker)
			err = fmt.Errorf("falha ao posicionar novo binário: %w", err)
			appendErrorLog(p, err)
			return err
		}
	}

	// 4. Relança o aplicativo (nova versão) e supervisiona os primeiros segundos.
	child, err := spawn(p.self)
	if err != nil {
		return rollbackToBackup(p, spawn, fmt.Sprintf("falha ao iniciar novo binário: %v", err))
	}
	select {
	case <-child.done:
		return rollbackToBackup(p, spawn,
			fmt.Sprintf("novo binário encerrou logo após iniciar (pid %d)", child.pid))
	case <-time.After(superviseFor):
		// 5. Nova versão saudável: backup e marker podem ser removidos.
		_ = os.Remove(p.backup())
		_ = os.Remove(p.marker)
		log.Printf("[updater] atualização aplicada com sucesso (nova versão rodando, pid %d)", child.pid)
		return nil
	}
}

// rollbackToBackup devolve a versão anterior ao lugar, relança o app e registra
// o motivo. Erros de rollback críticos são logados no arquivo de erros.
func rollbackToBackup(p applyPaths, spawn spawnFn, reason string) error {
	broken := p.self + ".broken-" + time.Now().Format("20060102-150405")
	if _, err := os.Stat(p.self); err == nil {
		if mvErr := os.Rename(p.self, broken); mvErr == nil {
			log.Printf("[updater] binário problemático movido para %s", broken)
			cleanOldBroken(filepath.Dir(p.self), filepath.Base(p.self))
		}
	}
	if _, err := os.Stat(p.backup()); err == nil {
		if _, serr := os.Stat(p.self); os.IsNotExist(serr) {
			if rerr := os.Rename(p.backup(), p.self); rerr == nil {
				log.Printf("[updater] versão anterior restaurada em %s", p.self)
				if runtime.GOOS != "windows" {
					_ = os.Chmod(p.self, 0o755)
				}
				if _, serr := spawn(p.self); serr != nil {
					log.Printf("[updater] falha ao relançar o aplicativo: %v", serr)
				}
			} else {
				appendErrorLog(p, fmt.Errorf("CRÍTICO: rollback falhou (%v); backup em %s — %s", rerr, p.backup(), reason))
				return fmt.Errorf("atualização falhou e rollback falhou (%v); backup em %s", rerr, p.backup())
			}
		}
	}
	_ = os.Remove(p.marker)
	appendErrorLog(p, errors.New(reason))
	return errors.New(reason)
}

func cleanOldBroken(dir, baseName string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var brokens []string
	prefix := baseName + ".broken-"
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			brokens = append(brokens, filepath.Join(dir, e.Name()))
		}
	}
	if len(brokens) > 3 {
		sort.Strings(brokens)
		for _, old := range brokens[:len(brokens)-3] {
			_ = os.Remove(old)
		}
	}
}

// RecoverInterrupted é chamado no boot normal de ambos os entrypoints.
// Se existe marker de atualização em andamento:
//   - self ausente + .old presente → restaura a versão anterior;
//   - self presente → a nova versão assumiu, apenas remove .old.
//
// Nunca retorna erro fatal: pior caso é log.
func RecoverInterrupted(self string) error {
	return recoverInterrupted(defaultApplyPaths(self))
}

func recoverInterrupted(p applyPaths) error {
	if _, err := os.Stat(p.marker); err != nil {
		return nil // sem marker → nada a fazer
	}
	if _, err := os.Stat(p.self); os.IsNotExist(err) {
		if _, err2 := os.Stat(p.backup()); err2 == nil {
			if rerr := os.Rename(p.backup(), p.self); rerr == nil {
				log.Printf("[updater] recuperação: versão anterior restaurada de %s", p.backup())
			}
		}
	} else if _, err2 := os.Stat(p.backup()); err2 == nil {
		_ = os.Remove(p.backup())
	}
	_ = os.Remove(p.marker)
	return nil
}

// DeleteStaleBackup remove o backup da versão anterior, se existir (best-effort).
// Chamado após inicialização saudável do app.
func DeleteStaleBackup(self string) {
	deleteStaleBackup(defaultApplyPaths(self))
}

func deleteStaleBackup(p applyPaths) {
	if _, err := os.Stat(p.backup()); err == nil {
		if err := os.Remove(p.backup()); err == nil {
			log.Printf("[updater] backup da versão anterior removido (%s)", p.backup())
		}
	}
}

func writeMarker(p applyPaths, oldPid int, newBin string) error {
	if p.marker == "" {
		return errors.New("caminho do marker indefinido")
	}
	_ = os.MkdirAll(filepath.Dir(p.marker), 0o755)
	data, err := json.Marshal(updateMarker{
		OldPID:    oldPid,
		StartedAt: time.Now(),
		Self:      p.self,
		NewBin:    newBin,
	})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p.marker, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

func appendErrorLog(p applyPaths, err error) {
	if p.errorLog == "" || err == nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p.errorLog), 0o755)
	f, ferr := os.OpenFile(p.errorLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if ferr != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "[%s] %v\n", time.Now().Format(time.RFC3339), err)
}

// waitForProcessExit aguarda o app antigo encerrar (ou o exe destravar) até o
// orçamento informado. Padrões por plataforma em process_unix.go/process_windows.go.
func waitForProcessExit(p applyPaths, oldPid int, budget time.Duration) error {
	deadline := time.Now().Add(budget)
	for {
		if processExited(p, oldPid) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("processo antigo (pid %d) não encerrou em %s", oldPid, budget)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
