import React, { useCallback, useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import {
  copyToClipboard,
  fetchArtifacts,
  fetchChangedFiles,
  fetchFileDiff,
  fetchOpenWithApps,
  openInEditor,
  openArtifactFolder,
  openExternalURL,
  openPathWith,
  type OpenWithApp
} from '../api'
import {
  Artifact,
  ChangedFile,
  ContextUsage,
  FileDiffResponse,
  Plan,
  SubagentUpdate,
  ToolCall
} from '../types'
import { DiffViewer } from './DiffViewer'
import { DiffFullScreen } from './DiffFullScreen'
import { ArtifactViewerModal } from './ArtifactViewerModal'
import { CheckIcon, CloseIcon, ExpandIcon, ExternalLinkIcon, FolderIcon, RefreshIcon, SpinnerIcon } from './icons'
import { StatusBadge } from './StatusBadge'

export type InspectorTab = 'activity' | 'changes' | 'plan' | 'runtime' | 'artifacts'

// Rótulos pt-BR dos status de subagente (o backend envia o status em inglês).
function subagentStatusLabel(status: string): string {
  switch (status) {
    case 'pending':
      return 'pendente'
    case 'queued':
      return 'na fila'
    case 'running':
      return 'em execução'
    case 'done':
    case 'completed':
      return 'concluído'
    case 'failed':
    case 'error':
      return 'falhou'
    default:
      return status
  }
}

// Estilo compartilhado dos itens do menu de contexto dos arquivos alterados.
const inspectorMenuItemStyle: React.CSSProperties = {
  display: 'flex',
  alignItems: 'center',
  gap: 8,
  padding: '6px 10px',
  borderRadius: 6,
  border: 'none',
  backgroundColor: 'transparent',
  color: 'var(--text-primary)',
  fontSize: 13,
  textAlign: 'left',
  width: '100%',
  cursor: 'pointer',
  transition: 'background 0.15s'
}

interface RightInspectorPanelProps {
  isOpen: boolean
  onClose: () => void
  conversationId?: string
  cwd?: string
  isStreaming: boolean
  isNativeEngine: boolean
  planActive: boolean
  onTogglePlanMode?: () => void
  activePlan: Plan | null
  activeToolCalls: ToolCall[]
  activeSubagents: SubagentUpdate[]
  contextUsage: ContextUsage | null
  onCompact?: () => Promise<void> | void
  onChangedCountChange?: (count: number) => void
  onCancelTurn?: () => void
}

function formatNum(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0'
  if (n < 1000) return String(Math.round(n))
  if (n < 1_000_000) return `${(n / 1000).toFixed(1)}K`
  return `${(n / 1_000_000).toFixed(1)}M`
}

export const RightInspectorPanel: React.FC<RightInspectorPanelProps> = ({
  isOpen,
  onClose,
  conversationId,
  cwd,
  isStreaming,
  isNativeEngine,
  planActive,
  onTogglePlanMode,
  activePlan,
  activeToolCalls,
  activeSubagents,
  contextUsage,
  onCompact,
  onChangedCountChange,
  onCancelTurn
}) => {
  const [tab, setTab] = useState<InspectorTab>('changes')
  const [changedFiles, setChangedFiles] = useState<ChangedFile[]>([])
  const [gitAvailable, setGitAvailable] = useState(true)
  const [gitReason, setGitReason] = useState<string | null>(null)
  const [loadingChanges, setLoadingChanges] = useState(false)
  const [selectedFile, setSelectedFile] = useState<string | null>(null)
  const [diff, setDiff] = useState<FileDiffResponse | null>(null)
  const [diffError, setDiffError] = useState<string | null>(null)
  const [loadingDiff, setLoadingDiff] = useState(false)
  // Path cujo diff está em tela cheia (evita abrir com o arquivo anterior).
  const [diffFullScreenPath, setDiffFullScreenPath] = useState<string | null>(null)
  const [toast, setToast] = useState<string | null>(null)
  const [changedMenu, setChangedMenu] = useState<{ rel: string; x: number; y: number } | null>(null)
  const [openApps, setOpenApps] = useState<OpenWithApp[]>([])
  const changedMenuRef = useRef<HTMLDivElement>(null)
  const diffRef = useRef<HTMLDivElement>(null)

  // Traz o diff para a vista assim que ele carrega (a lista pode estar longa).
  useEffect(() => {
    if (!diff || !diffRef.current) return
    diffRef.current.scrollIntoView({ block: 'nearest' })
  }, [diff])

  // Aviso simples de rodapé (auto-dismiss).
  useEffect(() => {
    if (!toast) return
    const t = setTimeout(() => setToast(null), 4000)
    return () => clearTimeout(t)
  }, [toast])

  // Carrega os aplicativos disponíveis para "Abrir com..." ao abrir o menu.
  useEffect(() => {
    if (!changedMenu || openApps.length > 0) return
    void fetchOpenWithApps().then(setOpenApps)
  }, [changedMenu])

  // Fecha o menu de contexto ao clicar fora ou Escape.
  useEffect(() => {
    if (!changedMenu) return
    const onDown = (e: MouseEvent) => {
      if (changedMenuRef.current && changedMenuRef.current.contains(e.target as Node)) return
      setChangedMenu(null)
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setChangedMenu(null)
    }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [changedMenu])

  const [artifacts, setArtifacts] = useState<Artifact[]>([])
  const [loadingArtifacts, setLoadingArtifacts] = useState(false)
  const [viewerArtifact, setViewerArtifact] = useState<Artifact | null>(null)
  const [compacting, setCompacting] = useState(false)

  // Marca quando cada tool call começou a ser vista em execução, para exibir o
  // tempo decorrido no painel de atividade (o evento não traz timestamp).
  const [startedAt, setStartedAt] = useState<Record<string, number>>({})
  // O estado do tick não é lido: o intervalo só força o recálculo do tempo
  // decorrido a cada segundo.
  const [, setTick] = useState(0)
  useEffect(() => {
    if (!isStreaming) return
    const t = setInterval(() => setTick((n) => n + 1), 1000)
    return () => clearInterval(t)
  }, [isStreaming])

  useEffect(() => {
    setStartedAt((prev) => {
      const next = { ...prev }
      let changed = false
      for (const tc of activeToolCalls) {
        if (tc.status === 'in_progress' && next[tc.id] === undefined) {
          next[tc.id] = Date.now()
          changed = true
        }
      }
      for (const id of Object.keys(next)) {
        if (!activeToolCalls.some((tc) => tc.id === id)) {
          delete next[id]
          changed = true
        }
      }
      return changed ? next : prev
    })
  }, [activeToolCalls])

  const runningCalls = activeToolCalls.filter((tc) => tc.status === 'in_progress')
  const runningCount = runningCalls.length

  const loadChanges = useCallback(async () => {
    if (!cwd) {
      setChangedFiles([])
      onChangedCountChange?.(0)
      return
    }
    setLoadingChanges(true)
    try {
      const res = await fetchChangedFiles(cwd)
      setChangedFiles(res.files || [])
      setGitAvailable(res.available !== false)
      setGitReason(res.reason || null)
      onChangedCountChange?.((res.files || []).length)
    } catch {
      setChangedFiles([])
    } finally {
      setLoadingChanges(false)
    }
  }, [cwd, onChangedCountChange])

  const loadArtifacts = useCallback(async () => {
    if (!conversationId) {
      setArtifacts([])
      return
    }
    setLoadingArtifacts(true)
    try {
      const list = await fetchArtifacts(conversationId)
      setArtifacts(list || [])
    } finally {
      setLoadingArtifacts(false)
    }
  }, [conversationId])

  useEffect(() => {
    if (!isStreaming && isOpen) {
      void loadChanges()
      void loadArtifacts()
    }
  }, [isStreaming, isOpen, cwd, conversationId, loadChanges, loadArtifacts])

  const handleSelectChangedFile = async (path: string) => {
    setSelectedFile(path)
    setLoadingDiff(true)
    setDiffError(null)
    try {
      const res = await fetchFileDiff(path, cwd)
      setDiff(res)
      if (res.binary) {
        setDiffError('Arquivo binário — não há diff textual para exibir.')
      } else if (!res.oldText && !res.newText) {
        setDiffError('Não foi possível obter o conteúdo do arquivo.')
      }
    } catch (err) {
      setDiff(null)
      setDiffError(err instanceof Error ? err.message : 'Falha ao carregar o diff')
    } finally {
      setLoadingDiff(false)
    }
  }

  // Caminho absoluto do arquivo alterado (paths da lista são relativos ao cwd).
  const absolutePath = (rel: string): string => {
    const clean = cwd ? cwd.replace(/[/\\]+$/, '') : ''
    if (!clean) return rel
    return `${clean}/${rel}`
  }

  const openChangedInApp = async (rel: string, app?: string) => {
    const abs = absolutePath(rel)
    try {
      if (app) {
        const ok = await openPathWith(abs, app)
        if (!ok) setToast('Não foi possível abrir com o aplicativo escolhido')
        return
      }
      await openInEditor(rel, cwd)
    } catch (err) {
      setToast(err instanceof Error ? err.message : 'Falha ao abrir o arquivo')
    }
  }

  const openChangedFolder = async (rel: string) => {
    const ok = await openArtifactFolder(absolutePath(rel))
    if (!ok) setToast('Não foi possível abrir a pasta')
  }

  // Muda automaticamente para Execução se subagentes entrarem em execução
  useEffect(() => {
    if (activeSubagents.some((s) => s.status === 'running')) {
      setTab('runtime')
    }
  }, [activeSubagents])

  if (!isOpen) return null

  const entries = activePlan?.entries || []
  const doneCount = entries.filter((e) => e.status === 'completed' || e.status === 'done').length

  return (
    <aside
      style={{
        width: 360,
        minWidth: 320,
        maxWidth: '42vw',
        height: '100%',
        borderLeft: '1px solid var(--border-subtle)',
        backgroundColor: 'var(--bg-sidebar)',
        display: 'flex',
        flexDirection: 'column',
        overflow: 'hidden'
      }}
    >
      {/* Abas superiores */}
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          padding: '8px 10px',
          borderBottom: '1px solid var(--border-subtle)',
          gap: 4
        }}
      >
        <div style={{ display: 'flex', gap: 4, flex: 1, minWidth: 0, flexWrap: 'wrap' }}>
          {([
            { id: 'activity', label: `Atividade${runningCount ? ` (${runningCount})` : ''}` },
            { id: 'changes', label: `Mudanças${changedFiles.length ? ` (${changedFiles.length})` : ''}` },
            { id: 'plan', label: `Plano${entries.length ? ` ${doneCount}/${entries.length}` : ''}` },
            { id: 'runtime', label: `Execução${activeSubagents.length ? ` (${activeSubagents.length})` : ''}` },
            { id: 'artifacts', label: `Artefatos${artifacts.length ? ` (${artifacts.length})` : ''}` }
          ] as Array<{ id: InspectorTab; label: string }>).map((t) => {
            const active = tab === t.id
            return (
              <button
                key={t.id}
                type="button"
                onClick={() => setTab(t.id)}
                style={{
                  padding: '4px 8px',
                  borderRadius: 8,
                  border: active ? '1px solid var(--accent-blue)' : '1px solid transparent',
                  backgroundColor: active ? 'rgba(66,133,244,0.14)' : 'transparent',
                  color: active ? 'var(--accent-blue)' : 'var(--text-secondary)',
                  fontSize: 12,
                  fontWeight: active ? 600 : 500,
                  cursor: 'pointer'
                }}
              >
                {t.label}
              </button>
            )
          })}
        </div>

        <button
          type="button"
          onClick={onClose}
          title="Fechar inspetor"
          style={{
            padding: 4,
            borderRadius: 6,
            border: 'none',
            backgroundColor: 'transparent',
            color: 'var(--text-muted)',
            cursor: 'pointer'
          }}
        >
          <CloseIcon size={14} />
        </button>
      </div>

      {/* Conteúdo das abas */}
      <div style={{ flex: 1, overflowY: 'auto', padding: 12, display: 'flex', flexDirection: 'column', gap: 12 }}>
        {tab === 'activity' && (
          <>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-primary)' }}>
                Atividade do turno
              </span>
              {isStreaming && onCancelTurn && (
                <button
                  type="button"
                  onClick={onCancelTurn}
                  title="Cancelar o turno em execução"
                  style={{
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 4,
                    padding: '3px 9px',
                    borderRadius: 8,
                    border: '1px solid var(--status-failed)',
                    backgroundColor: 'rgba(234,67,53,0.12)',
                    color: 'var(--status-failed)',
                    fontSize: 11,
                    fontWeight: 600,
                    cursor: 'pointer'
                  }}
                >
                  Parar
                </button>
              )}
            </div>

            {!isStreaming && activeToolCalls.length === 0 && (
              <div style={{ fontSize: 12, color: 'var(--text-muted)', padding: 12, textAlign: 'center' }}>
                Nenhuma atividade em andamento.
              </div>
            )}

            {runningCalls.length > 0 && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                <span style={{ fontSize: 11, color: 'var(--accent-blue)', fontWeight: 700, letterSpacing: '0.03em', textTransform: 'uppercase' }}>
                  Em execução ({runningCalls.length})
                </span>
                {runningCalls.map((tc) => {
                  const started = startedAt[tc.id]
                  const elapsed = started ? Math.max(0, Math.floor((Date.now() - started) / 1000)) : 0
                  return (
                    <div
                      key={tc.id}
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        gap: 8,
                        padding: '7px 9px',
                        borderRadius: 8,
                        border: '1px solid var(--accent-blue)',
                        backgroundColor: 'rgba(66,133,244,0.08)'
                      }}
                    >
                      <SpinnerIcon size={13} color="var(--accent-blue)" />
                      <span style={{ flex: 1, minWidth: 0, fontSize: 12, fontFamily: 'var(--font-mono)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        {tc.title || tc.name || tc.kind}
                      </span>
                      {started && (
                        <span style={{ fontSize: 11, color: 'var(--text-muted)', flexShrink: 0 }}>
                          {elapsed < 60 ? `${elapsed}s` : `${Math.floor(elapsed / 60)}m ${elapsed % 60}s`}
                        </span>
                      )}
                    </div>
                  )
                })}
              </div>
            )}

            {activeToolCalls.length > runningCalls.length && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                <span style={{ fontSize: 11, color: 'var(--text-muted)', fontWeight: 600, textTransform: 'uppercase', letterSpacing: '0.03em' }}>
                  Concluídas neste turno
                </span>
                {activeToolCalls
                  .filter((tc) => tc.status !== 'in_progress')
                  .map((tc) => (
                    <div
                      key={tc.id}
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 8,
                        padding: '5px 8px',
                        borderRadius: 7,
                        backgroundColor: 'var(--bg-card)',
                        fontSize: 12
                      }}
                    >
                      <span style={{ fontFamily: 'var(--font-mono)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        {tc.title || tc.name || tc.kind}
                      </span>
                      <span
                        style={{
                          color: tc.status === 'failed' ? 'var(--status-failed)' : 'var(--status-completed)',
                          flexShrink: 0
                        }}
                      >
                        {tc.status === 'failed' ? 'falhou' : 'concluído'}
                      </span>
                    </div>
                  ))}
              </div>
            )}
          </>
        )}

        {tab === 'changes' && (
          <>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-primary)' }}>
                Arquivos alterados no workspace
              </span>
              <button
                type="button"
                onClick={() => void loadChanges()}
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 4,
                  padding: '3px 8px',
                  borderRadius: 8,
                  border: '1px solid var(--border-card)',
                  backgroundColor: 'var(--bg-pill)',
                  color: 'var(--text-secondary)',
                  fontSize: 11,
                  cursor: 'pointer'
                }}
              >
                <RefreshIcon size={11} className={loadingChanges ? 'animate-spin' : ''} /> Atualizar
              </button>
            </div>

            {!gitAvailable && (
              <div style={{ fontSize: 12, color: 'var(--text-muted)', padding: 10, borderRadius: 8, backgroundColor: 'var(--bg-card)' }}>
                {gitReason || 'Workspace atual não é um repositório Git.'}
              </div>
            )}

            {gitAvailable && changedFiles.length === 0 && (
              <div style={{ fontSize: 12, color: 'var(--text-muted)', padding: 12, textAlign: 'center' }}>
                Nenhuma modificação pendente no Git.
              </div>
            )}

            {changedFiles.length > 0 && (
              <div
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 4,
                  // Com dezenas de arquivos, a lista ocupava toda a altura e o
                  // diff era renderizado fora da vista (parecia que o clique não
                  // fazia nada). Limita a lista e deixa o diff sempre visível.
                  maxHeight: 220,
                  overflowY: 'auto',
                  flexShrink: 0,
                  paddingRight: 2
                }}
              >
                {changedFiles.map((f) => {
                  const sel = selectedFile === f.path
                  return (
                    <div
                      key={f.path}
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        gap: 6,
                        padding: '4px 6px',
                        borderRadius: 8,
                        border: sel ? '1px solid var(--accent-blue)' : '1px solid var(--border-subtle)',
                        backgroundColor: sel ? 'rgba(66,133,244,0.12)' : 'var(--bg-card)'
                      }}
                    >
                      <button
                        type="button"
                        onClick={() => void handleSelectChangedFile(f.path)}
                        onDoubleClick={() => {
                          setSelectedFile(f.path)
                          setDiffFullScreenPath(f.path)
                          void handleSelectChangedFile(f.path)
                        }}
                        onContextMenu={(e) => {
                          e.preventDefault()
                          e.stopPropagation()
                          setChangedMenu({ rel: f.path, x: e.clientX, y: e.clientY })
                        }}
                        title="Clique para ver o diff • botão direito para abrir no editor/pasta"
                        style={{
                          flex: 1,
                          minWidth: 0,
                          display: 'flex',
                          alignItems: 'center',
                          justifyContent: 'space-between',
                          gap: 8,
                          padding: '2px 2px',
                          border: 'none',
                          background: 'none',
                          color: 'var(--text-primary)',
                          fontSize: 12,
                          fontFamily: 'var(--font-mono)',
                          textAlign: 'left',
                          cursor: 'pointer'
                        }}
                      >
                        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{f.path}</span>
                        <span
                          style={{
                            fontSize: 10,
                            fontWeight: 700,
                            padding: '1px 5px',
                            borderRadius: 5,
                            backgroundColor: 'var(--bg-pill)',
                            color: 'var(--accent-blue)',
                            flexShrink: 0
                          }}
                        >
                          {f.status}
                        </span>
                      </button>
                      <button
                        type="button"
                        onClick={() => void openChangedInApp(f.path)}
                        title="Abrir no editor"
                        style={{ padding: 2, color: 'var(--text-muted)', cursor: 'pointer', flexShrink: 0 }}
                      >
                        <ExternalLinkIcon size={13} />
                      </button>
                    </div>
                  )
                })}
              </div>
            )}

            {loadingDiff && (
              <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 12, color: 'var(--text-muted)' }}>
                <SpinnerIcon size={13} /> Carregando diff...
              </div>
            )}

            {!loadingDiff && diffError && (
              <div
                style={{
                  fontSize: 12,
                  color: 'var(--status-failed)',
                  padding: 8,
                  borderRadius: 8,
                  backgroundColor: 'rgba(234,67,53,0.10)'
                }}
              >
                {diffError}
              </div>
            )}

            {!loadingDiff && !diffError && diff && (
              <div ref={diffRef} style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                  <span style={{ fontSize: 11, color: 'var(--text-muted)', fontFamily: 'var(--font-mono)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {diff.path}
                  </span>
                  <div style={{ display: 'flex', gap: 4, flexShrink: 0 }}>
                    <button
                      type="button"
                      onClick={() => setDiffFullScreenPath(diff.path)}
                      title="Expandir para tela cheia"
                      style={{
                        display: 'inline-flex',
                        alignItems: 'center',
                        gap: 4,
                        padding: '3px 8px',
                        borderRadius: 8,
                        border: '1px solid var(--border-card)',
                        backgroundColor: 'var(--bg-pill)',
                        color: 'var(--text-secondary)',
                        fontSize: 11,
                        cursor: 'pointer'
                      }}
                    >
                      <ExpandIcon size={12} /> Expandir
                    </button>
                    <button
                      type="button"
                      onClick={() => void openChangedInApp(diff.path)}
                      title="Abrir no editor"
                      style={{
                        display: 'inline-flex',
                        alignItems: 'center',
                        gap: 4,
                        padding: '3px 8px',
                        borderRadius: 8,
                        border: '1px solid var(--border-card)',
                        backgroundColor: 'var(--bg-pill)',
                        color: 'var(--text-secondary)',
                        fontSize: 11,
                        cursor: 'pointer'
                      }}
                    >
                      Abrir no editor
                    </button>
                    <button
                      type="button"
                      onClick={() => void openChangedFolder(diff.path)}
                      title="Abrir na pasta"
                      style={{
                        display: 'inline-flex',
                        alignItems: 'center',
                        gap: 4,
                        padding: '3px 8px',
                        borderRadius: 8,
                        border: '1px solid var(--border-card)',
                        backgroundColor: 'var(--bg-pill)',
                        color: 'var(--text-secondary)',
                        fontSize: 11,
                        cursor: 'pointer'
                      }}
                    >
                      Abrir pasta
                    </button>
                  </div>
                </div>
                {diff.truncated && (
                  <div style={{ fontSize: 11, color: 'var(--text-muted)' }}>
                    Conteúdo grande: diff limitado aos primeiros 512 KB do arquivo.
                  </div>
                )}
                <DiffViewer
                  oldString={diff.oldText || ''}
                  newString={diff.newText || ''}
                  filePath={diff.path}
                  maxHeight={340}
                />
              </div>
            )}
          </>
        )}

        {tab === 'plan' && (
          <>
            <div
              style={{
                padding: 10,
                borderRadius: 10,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-card)',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                gap: 8
              }}
            >
              <div>
                <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>Modo Plano</div>
                <div style={{ fontSize: 11, color: 'var(--text-muted)' }}>
                  {planActive ? 'Ativo — aprovar plano via exit_plan_mode' : 'Inativo — execução direta'}
                </div>
              </div>
              {(isNativeEngine || planActive) && onTogglePlanMode && (
                <button
                  type="button"
                  onClick={onTogglePlanMode}
                  style={{
                    padding: '5px 10px',
                    borderRadius: 8,
                    border: 'none',
                    backgroundColor: planActive ? 'var(--status-failed)' : 'var(--accent-blue)',
                    color: '#fff',
                    fontSize: 12,
                    fontWeight: 600,
                    cursor: 'pointer'
                  }}
                >
                  {planActive ? 'Desativar' : 'Ativar'}
                </button>
              )}
            </div>

            {entries.length === 0 ? (
              <div style={{ fontSize: 12, color: 'var(--text-muted)', padding: 12, textAlign: 'center' }}>
                Nenhuma lista de tarefas (todo_write) registrada neste turno ainda.
              </div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                <div style={{ fontSize: 11, color: 'var(--text-muted)' }}>
                  Progresso: {doneCount}/{entries.length} concluídas
                </div>
                {entries.map((e, i) => {
                  const done = e.status === 'completed' || e.status === 'done'
                  const prog = e.status === 'in_progress'
                  return (
                    <div
                      key={i}
                      style={{
                        display: 'flex',
                        alignItems: 'flex-start',
                        gap: 8,
                        padding: '7px 9px',
                        borderRadius: 8,
                        border: '1px solid var(--border-subtle)',
                        backgroundColor: 'var(--bg-card)',
                        fontSize: 12,
                        color: done ? 'var(--text-muted)' : 'var(--text-primary)',
                        textDecoration: done ? 'line-through' : 'none'
                      }}
                    >
                      <span style={{ marginTop: 1 }}>
                        {done ? (
                          <CheckIcon size={13} color="var(--status-completed)" />
                        ) : prog ? (
                          <SpinnerIcon size={13} color="var(--status-progress)" />
                        ) : (
                          <span
                            style={{
                              display: 'inline-block',
                              width: 6,
                              height: 6,
                              margin: '4px 3px 0 4px',
                              borderRadius: '50%',
                              backgroundColor: 'var(--text-muted)'
                            }}
                          />
                        )}
                      </span>
                      <span>{e.content}</span>
                    </div>
                  )
                })}
              </div>
            )}
          </>
        )}

        {tab === 'runtime' && (
          <>
            {/* Contexto & Uso */}
            <div
              style={{
                padding: 12,
                borderRadius: 10,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-card)',
                display: 'flex',
                flexDirection: 'column',
                gap: 8
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>Contexto & Tokens</span>
                {contextUsage && (
                  <span style={{ fontSize: 11, fontFamily: 'var(--font-mono)', color: 'var(--accent-blue)' }}>
                    {contextUsage.percent.toFixed(1)}%
                  </span>
                )}
              </div>
              {contextUsage ? (
                <>
                  <div style={{ fontSize: 12, color: 'var(--text-secondary)', fontFamily: 'var(--font-mono)' }}>
                    ~{formatNum(contextUsage.projectedTokens || contextUsage.usedTokens)} / {formatNum(contextUsage.contextWindow)} tokens
                  </div>
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '4px 8px', fontSize: 11, color: 'var(--text-muted)' }}>
                    <span>Prompt: ~{formatNum(contextUsage.breakdown?.systemTokens || 0)}</span>
                    <span>Tools: ~{formatNum(contextUsage.breakdown?.toolsTokens || 0)}</span>
                    <span>Msgs: ~{formatNum(contextUsage.breakdown?.messageTokens || 0)}</span>
                    <span>Passos: {contextUsage.usage?.steps || 0}</span>
                    <span>Entrada: {formatNum(contextUsage.usage?.uncachedInputTokens || 0)}</span>
                    <span>Cache hit: {formatNum(contextUsage.usage?.cacheReadTokens || 0)}</span>
                  </div>
                  {(contextUsage.usage?.steps || 0) > 1 && (
                    <div style={{ fontSize: 11, color: 'var(--text-muted)' }}>
                      {formatNum(
                        Math.round(
                          (contextUsage.usage.uncachedInputTokens + contextUsage.usage.cacheReadTokens) /
                            Math.max(1, contextUsage.usage.steps)
                        )
                      )}{' '}
                      tokens de entrada por passo. Os schemas de ferramentas/MCP são reenviados em cada
                      passo — desative MCPs pesados em Configurações para reduzir o custo.
                    </div>
                  )}
                  {isNativeEngine && onCompact && (
                    <button
                      type="button"
                      disabled={isStreaming || compacting}
                      onClick={async () => {
                        setCompacting(true)
                        try {
                          await onCompact()
                        } finally {
                          setCompacting(false)
                        }
                      }}
                      style={{
                        marginTop: 4,
                        padding: '6px 10px',
                        borderRadius: 8,
                        border: '1px solid var(--border-card)',
                        backgroundColor: 'var(--bg-pill)',
                        color: 'var(--text-primary)',
                        fontSize: 12,
                        fontWeight: 500,
                        cursor: isStreaming || compacting ? 'not-allowed' : 'pointer'
                      }}
                    >
                      {compacting ? 'Compactando...' : 'Compactar contexto (/compact)'}
                    </button>
                  )}
                </>
              ) : (
                <div style={{ fontSize: 12, color: 'var(--text-muted)' }}>
                  Aguardando primeira chamada do turno para medir tokens.
                </div>
              )}
            </div>

            {/* Subagentes */}
            <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-primary)' }}>
                Subagentes ({activeSubagents.length})
              </span>
              {activeSubagents.length === 0 ? (
                <div style={{ fontSize: 12, color: 'var(--text-muted)' }}>Nenhum subagente executado neste turno.</div>
              ) : (
                activeSubagents.map((s) => (
                  <div
                    key={s.id}
                    style={{
                      padding: 9,
                      borderRadius: 9,
                      border: '1px solid var(--border-subtle)',
                      backgroundColor: 'var(--bg-card)',
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 4
                    }}
                  >
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
                      <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-primary)' }}>
                        {s.name} {s.preset ? `(${s.preset})` : ''}
                      </span>
                      <span style={{ fontSize: 11, color: s.status === 'failed' ? 'var(--status-failed)' : s.status === 'running' ? 'var(--accent-blue)' : 'var(--status-completed)' }}>
                        {s.status === 'running' ? s.currentTool || 'em execução' : subagentStatusLabel(s.status)}
                      </span>
                    </div>
                    <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{s.description}</div>
                    {(s.summary || s.error) && (
                      <div style={{ fontSize: 11, color: s.error ? 'var(--status-failed)' : 'var(--text-muted)', whiteSpace: 'pre-wrap' }}>
                        {s.error || s.summary}
                      </div>
                    )}
                  </div>
                ))
              )}
            </div>

            {/* Tool calls recentes */}
            {activeToolCalls.length > 0 && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-primary)' }}>
                  Chamadas do turno ({activeToolCalls.length})
                </span>
                {activeToolCalls.map((tc) => (
                  <div
                    key={tc.id}
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      gap: 8,
                      padding: '5px 8px',
                      borderRadius: 7,
                      backgroundColor: 'var(--bg-card)',
                      fontSize: 12
                    }}
                  >
                    <span style={{ fontFamily: 'var(--font-mono)', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                      {tc.title || tc.name}
                    </span>
                    <StatusBadge status={tc.status} />
                  </div>
                ))}
              </div>
            )}
          </>
        )}

        {tab === 'artifacts' && (
          <>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-primary)' }}>
                Artefatos ({artifacts.length})
              </span>
              <button
                type="button"
                onClick={() => void loadArtifacts()}
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 4,
                  padding: '3px 8px',
                  borderRadius: 8,
                  border: '1px solid var(--border-card)',
                  backgroundColor: 'var(--bg-pill)',
                  color: 'var(--text-secondary)',
                  fontSize: 11,
                  cursor: 'pointer'
                }}
              >
                <RefreshIcon size={11} className={loadingArtifacts ? 'animate-spin' : ''} /> Atualizar
              </button>
            </div>
            {artifacts.length === 0 ? (
              <div style={{ fontSize: 12, color: 'var(--text-muted)', padding: 12, textAlign: 'center' }}>
                Nenhum artefato encontrado nesta conversa.
              </div>
            ) : (
              artifacts.map((a) => (
                <div
                  key={a.path}
                  style={{
                    padding: '7px 9px',
                    borderRadius: 8,
                    border: '1px solid var(--border-subtle)',
                    backgroundColor: 'var(--bg-card)',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 6
                  }}
                >
                  <button
                    type="button"
                    onClick={() => (a.isDir ? void openArtifactFolder(a.path) : setViewerArtifact(a))}
                    style={{
                      flex: 1,
                      minWidth: 0,
                      textAlign: 'left',
                      border: 'none',
                      backgroundColor: 'transparent',
                      color: 'var(--text-primary)',
                      fontSize: 12,
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                      whiteSpace: 'nowrap',
                      cursor: 'pointer',
                      display: 'inline-flex',
                      alignItems: 'center',
                      gap: 5
                    }}
                    title={a.isDir ? 'Abrir pasta no sistema' : a.path}
                  >
                    {a.isDir && (
                      <span style={{ flexShrink: 0, display: 'inline-flex', alignItems: 'center' }}>
                        <FolderIcon size={12} color="var(--accent-blue)" />
                      </span>
                    )}
                    <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                      {a.isDir ? `${a.name}/` : a.name}
                    </span>
                  </button>
                  <button
                    type="button"
                    onClick={() => void openArtifactFolder(a.path)}
                    title="Abrir pasta"
                    style={{
                      display: 'inline-flex',
                      alignItems: 'center',
                      border: 'none',
                      backgroundColor: 'transparent',
                      color: 'var(--text-muted)',
                      fontSize: 11,
                      cursor: 'pointer'
                    }}
                  >
                    <FolderIcon size={13} />
                  </button>
                  <button
                    type="button"
                    onClick={() => void openExternalURL(a.path)}
                    title="Abrir externamente"
                    style={{ border: 'none', backgroundColor: 'transparent', color: 'var(--accent-blue)', fontSize: 11, cursor: 'pointer' }}
                  >
                    Abrir
                  </button>
                </div>
              ))
            )}
          </>
        )}
      </div>

      {viewerArtifact && <ArtifactViewerModal artifact={viewerArtifact} onClose={() => setViewerArtifact(null)} />}

      {/* Diff em tela cheia (botão "Expandir" / duplo clique) */}
      {diffFullScreenPath && (
        <DiffFullScreen
          diff={
            diff && diff.path === diffFullScreenPath
              ? diff
              : { path: diffFullScreenPath, oldText: '', newText: '' }
          }
          loading={!diff || diff.path !== diffFullScreenPath}
          error={diff && diff.path === diffFullScreenPath ? diffError : null}
          onClose={() => setDiffFullScreenPath(null)}
          onOpenFile={() => void openChangedInApp(diffFullScreenPath)}
          onOpenFolder={() => void openChangedFolder(diffFullScreenPath)}
        />
      )}

      {/* Menu de contexto dos arquivos alterados (botão direito) */}
      {changedMenu &&
        createPortal(
          <div
            ref={changedMenuRef}
            style={{
              position: 'fixed',
              left: Math.min(changedMenu.x, window.innerWidth - 240),
              top: Math.min(changedMenu.y, window.innerHeight - 220),
              zIndex: 10000,
              minWidth: 220,
              backgroundColor: 'var(--bg-dropdown)',
              border: '1px solid var(--border-card)',
              borderRadius: 10,
              boxShadow: 'var(--shadow-dropdown)',
              padding: 4,
              display: 'flex',
              flexDirection: 'column',
              gap: 2
            }}
            onMouseDown={(e) => e.stopPropagation()}
          >
            <div
              style={{
                fontSize: 11,
                color: 'var(--text-muted)',
                fontFamily: 'var(--font-mono)',
                padding: '4px 8px 2px',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
                whiteSpace: 'nowrap'
              }}
              title={changedMenu.rel}
            >
              {changedMenu.rel}
            </div>
            <button
              type="button"
              onClick={() => {
                const rel = changedMenu.rel
                setChangedMenu(null)
                void openChangedInApp(rel)
              }}
              style={inspectorMenuItemStyle}
            >
              <ExternalLinkIcon size={14} /> Abrir no editor padrão
            </button>
            {openApps.map((a) => (
              <button
                key={a.id}
                type="button"
                onClick={() => {
                  const rel = changedMenu.rel
                  setChangedMenu(null)
                  void openChangedInApp(rel, a.id)
                }}
                style={{ ...inspectorMenuItemStyle, paddingLeft: 24, fontSize: 13 }}
              >
                {a.label}
              </button>
            ))}
            <button
              type="button"
              onClick={() => {
                const rel = changedMenu.rel
                setChangedMenu(null)
                void openChangedFolder(rel)
              }}
              style={inspectorMenuItemStyle}
            >
              <ExternalLinkIcon size={14} /> Abrir na pasta
            </button>
            <button
              type="button"
              onClick={() => {
                const rel = changedMenu.rel
                setChangedMenu(null)
                void copyToClipboard(rel)
              }}
              style={inspectorMenuItemStyle}
            >
              <ExternalLinkIcon size={14} /> Copiar caminho completo
            </button>
          </div>,
          document.body
        )}

      {toast && (
        <div
          style={{
            position: 'fixed',
            bottom: 20,
            left: '50%',
            transform: 'translateX(-50%)',
            zIndex: 10001,
            padding: '8px 14px',
            borderRadius: 10,
            backgroundColor: 'var(--bg-modal)',
            border: '1px solid var(--status-failed)',
            color: 'var(--text-primary)',
            fontSize: 12,
            boxShadow: 'var(--shadow-dropdown)',
            maxWidth: '80vw'
          }}
        >
          {toast}
        </div>
      )}
    </aside>
  )
}
