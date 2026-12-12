import React, { useRef, useEffect, useState, useCallback, useMemo } from 'react'
import { MessageBubble } from './MessageBubble'
import { PromptBar } from './PromptBar'
import { LiveActivityRow } from './LiveActivityRow'
import { ToolTraceSummary } from './ToolTraceSummary'
import { TodoPanel } from './TodoPanel'
import { SubagentPanel } from './SubagentPanel'
import { MarkdownRenderer } from './MarkdownRenderer'
import { ArtifactViewerModal } from './ArtifactViewerModal'
import { copyToClipboard, fetchArtifacts, openArtifactFolder, openExternalURL } from '../api'
import { ChevronDownIcon, CopyIcon, FolderIcon, GeminiSparkle, RefreshIcon } from './icons'
import { artifactIcon } from './artifactIcon'
import { Artifact, ContextUsage, Message, Model, ModesInfo, PermissionRequest, Plan, SubagentUpdate, ToolCall } from '../types'

interface ChatViewProps {
  messages: Message[]
  streamingText: string
  streamingThought: string
  activeToolCalls: ToolCall[]
  pendingPermission: PermissionRequest | null
  activePlan: Plan | null
  isStreaming: boolean
  draftResetKey?: number
  onSend: (text: string) => void
  onCancel: () => void
  onRespondPermission: (callId: string, allow: boolean) => void
  models: Model[]
  selectedModelId: string
  onSelectModel: (id: string) => void
  modes?: ModesInfo | null
  selectedModeId?: string
  onSelectMode?: (id: string) => void
  files?: string[]
  onAddFiles?: (files: string[]) => void
  onRemoveFile?: (index: number) => void
  cwd?: string
  onRegenerate?: () => void
  onEditMessage?: (newText: string) => void
  conversationTitle?: string
  conversationId?: string
  locked?: boolean
  onLogin?: () => void
  loginPending?: boolean
  authError?: string | null
  isNativeEngine?: boolean
  planActive?: boolean
  onTogglePlanMode?: () => void
  contextUsage?: ContextUsage | null
  onCompact?: () => Promise<void> | void
  activeSubagents?: SubagentUpdate[]
  uiMode?: 'simple' | 'complete'
  onToggleUIMode?: () => void
  reasoningEffort?: string
  onSelectReasoningEffort?: (effort: string) => void
}

// WorkingIndicator: mostra que o agente está trabalhando enquanto nenhum
// conteúdo visível chegou (igual ao "Working 5s" do ZCode)
const WorkingIndicator: React.FC = () => {
  const [elapsed, setElapsed] = useState(0)
  useEffect(() => {
    const t = setInterval(() => setElapsed((s) => s + 1), 1000)
    return () => clearInterval(t)
  }, [])
  const label = elapsed < 60 ? `${elapsed}s` : `${Math.floor(elapsed / 60)}m ${elapsed % 60}s`
  return (
    <div style={{ display: 'flex', alignItems: 'center', gap: 8, margin: '18px 0 6px 0' }}>
      <GeminiSparkle size={16} className="animate-spin" color="var(--accent-blue)" />
      <span className="text-shimmer" style={{ fontSize: 13, fontWeight: 500 }}>Trabalhando</span>
      <span
        style={{
          fontSize: 12,
          color: 'var(--text-muted)',
          fontFamily: 'var(--font-mono)',
          fontVariantNumeric: 'tabular-nums'
        }}
      >
        {label}
      </span>
    </div>
  )
}

const INITIAL_VISIBLE_MESSAGES = 80
const VISIBLE_MESSAGES_STEP = 80

interface MessageHistoryListProps {
  visibleMessages: Message[]
  hiddenCount: number
  onLoadMore: () => void
  onShowAll: () => void
  onRespondPermission: (callId: string, allow: boolean) => void
  onRegenerate?: () => void
  onEditMessage?: (newText: string) => void
  isStreaming: boolean
  conversationTitle?: string
  redirectUrls: string[]
  cwd?: string
}

const MessageHistoryList: React.FC<MessageHistoryListProps> = React.memo(({
  visibleMessages,
  hiddenCount,
  onLoadMore,
  onShowAll,
  onRespondPermission,
  onRegenerate,
  onEditMessage,
  isStreaming,
  conversationTitle,
  redirectUrls,
  cwd
}) => {
  const { lastUserIdx, lastAssistantOrErrIdx } = useMemo(() => {
    let uIdx = -1
    let aIdx = -1
    for (let i = visibleMessages.length - 1; i >= 0; i--) {
      if (uIdx === -1 && visibleMessages[i].role === 'user') uIdx = i
      if (aIdx === -1 && (visibleMessages[i].role === 'assistant' || visibleMessages[i].role === 'error')) {
        aIdx = i
      }
      if (uIdx !== -1 && aIdx !== -1) break
    }
    return { lastUserIdx: uIdx, lastAssistantOrErrIdx: aIdx }
  }, [visibleMessages])

  const stableRegen = !isStreaming ? onRegenerate : undefined
  const stableEdit = !isStreaming ? onEditMessage : undefined

  // Agrupa execuções do agente (tool calls + raciocínio) em um resumo discreto
  // por turno, para reduzir o ruído vertical do histórico.
  const renderUnits = useMemo(() => {
    type Unit =
      | { kind: 'msg'; message: Message; key: string }
      | { kind: 'trace'; messages: Message[]; key: string }
    const units: Unit[] = []
    let i = 0
    while (i < visibleMessages.length) {
      const msg = visibleMessages[i]
      if (msg.role === 'tool_call' || msg.role === 'thought') {
        // Coleta a corrida consecutiva de tool_calls/thoughts em um único trace.
        const run: Message[] = []
        let j = i
        while (
          j < visibleMessages.length &&
          (visibleMessages[j].role === 'tool_call' || visibleMessages[j].role === 'thought')
        ) {
          run.push(visibleMessages[j])
          j++
        }
        units.push({ kind: 'trace', messages: run, key: `trace-${run[0].id || run[0].seq}` })
        i = j
        continue
      }
      units.push({ kind: 'msg', message: msg, key: `${msg.id || `msg-${msg.role}-${msg.seq}`}` })
      i++
    }
    return units
  }, [visibleMessages])

  return (
    <>
      {hiddenCount > 0 && (
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            gap: 8,
            margin: '4px 0 16px 0',
            flexWrap: 'wrap'
          }}
        >
          <button
            type="button"
            onClick={onLoadMore}
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 6,
              padding: '6px 14px',
              borderRadius: 14,
              backgroundColor: 'var(--bg-pill)',
              border: '1px solid var(--border-card)',
              color: 'var(--text-secondary)',
              fontSize: 12,
              fontWeight: 500,
              cursor: 'pointer'
            }}
          >
            <span style={{ display: 'flex', alignItems: 'center', transform: 'rotate(180deg)' }}>
              <ChevronDownIcon size={12} />
            </span>
            Carregar +{Math.min(VISIBLE_MESSAGES_STEP, hiddenCount)} mensagens anteriores ({hiddenCount} ocultas)
          </button>
          <button
            type="button"
            onClick={onShowAll}
            style={{
              padding: '6px 12px',
              borderRadius: 14,
              backgroundColor: 'transparent',
              border: '1px solid var(--border-subtle)',
              color: 'var(--text-muted)',
              fontSize: 12,
              cursor: 'pointer'
            }}
          >
            Mostrar tudo
          </button>
        </div>
      )}

      {renderUnits.map((unit) => {
        if (unit.kind === 'trace') {
          return (
            <div key={unit.key} className="chat-msg-item">
              <ToolTraceSummary messages={unit.messages} />
            </div>
          )
        }
        const msg = unit.message
        const mi = visibleMessages.indexOf(msg)
        return (
          <div key={unit.key} id={`msg-${msg.id}`} className="chat-msg-item">
            <MessageBubble
              message={msg}
              onRespondPermission={onRespondPermission}
              onRegenerate={stableRegen}
              onEdit={stableEdit}
              showRegenerate={mi === lastAssistantOrErrIdx}
              showEdit={mi === lastUserIdx}
              conversationTitle={conversationTitle}
              redirectUrls={redirectUrls}
              cwd={cwd}
            />
          </div>
        )
      })}
    </>
  )
})

export const ChatView: React.FC<ChatViewProps> = ({
  messages,
  streamingText,
  streamingThought,
  activeToolCalls,
  pendingPermission,
  activePlan,
  isStreaming,
  draftResetKey,
  onSend,
  onCancel,
  onRespondPermission,
  models,
  selectedModelId,
  onSelectModel,
  modes,
  selectedModeId,
  onSelectMode,
  files = [],
  onAddFiles,
  onRemoveFile,
  cwd,
  onRegenerate,
  onEditMessage,
  conversationTitle,
  conversationId,
  locked,
  onLogin,
  loginPending,
  authError,
  isNativeEngine,
  planActive,
  onTogglePlanMode,
  contextUsage,
  onCompact,
  activeSubagents = [],
  uiMode = 'simple',
  onToggleUIMode,
  reasoningEffort,
  onSelectReasoningEffort
}) => {
  const [visibleCount, setVisibleCount] = useState<number>(INITIAL_VISIBLE_MESSAGES)
  const isNearBottomRef = useRef<boolean>(true)

  // Espaço reservado abaixo das mensagens = altura real do composer fixo.
  // O GoalBar e o painel de contexto mudam essa altura; um padding fixo fazia a
  // caixa de entrada cobrir a última linha de botões da resposta.
  const [composerHeight, setComposerHeight] = useState<number>(140)
  const composerRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const el = composerRef.current
    if (!el) return
    const measure = () => {
      const h = Math.ceil(el.getBoundingClientRect().height)
      if (h > 0 && Math.abs(h - composerHeight) > 1) setComposerHeight(h)
    }
    measure()
    if (typeof ResizeObserver === 'undefined') {
      window.addEventListener('resize', measure)
      return () => window.removeEventListener('resize', measure)
    }
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [composerHeight])

  useEffect(() => {
    setVisibleCount(INITIAL_VISIBLE_MESSAGES)
    isNearBottomRef.current = true
  }, [conversationId])

  const { visibleMessages, hiddenCount } = useMemo(() => {
    if (messages.length <= visibleCount) {
      return { visibleMessages: messages, hiddenCount: 0 }
    }
    const start = messages.length - visibleCount
    return {
      visibleMessages: messages.slice(start),
      hiddenCount: start
    }
  }, [messages, visibleCount])

  // Coleta URLs grounding-api-redirect dos tool calls (memoizado; array vazio estável)
  const redirectUrls = useMemo(() => {
    const urls: string[] = []
    const seen = new Set<string>()
    const regex = /https:\/\/[^\s"']+grounding-api-redirect\/[^\s"'"')]+/g
    for (const msg of messages) {
      if (msg.role === 'tool_call' && msg.meta) {
        try {
          const tc = JSON.parse(msg.meta) as ToolCall
          const targets: string[] = []
          if (tc.rawInput) {
            targets.push(JSON.stringify(tc.rawInput))
          }
          if (typeof tc.rawOutput === 'string') {
            targets.push(tc.rawOutput)
          }
          for (const t of targets) {
            let m: RegExpExecArray | null
            regex.lastIndex = 0
            while ((m = regex.exec(t)) !== null) {
              const u = m[0]
              if (!seen.has(u)) {
                seen.add(u)
                urls.push(u)
              }
            }
          }
        } catch {
          // ignore
        }
      }
    }
    return urls
  }, [messages])

  // ===== Artefatos da conversa =====
  const [artifacts, setArtifacts] = useState<Artifact[]>([])
  const [artifactsOpen, setArtifactsOpen] = useState<boolean>(false)
  const [loadingArtifacts, setLoadingArtifacts] = useState<boolean>(false)

  const loadArtifacts = useCallback(async () => {
    if (!conversationId) return
    setLoadingArtifacts(true)
    const list = await fetchArtifacts(conversationId)
    setArtifacts(list)
    setLoadingArtifacts(false)
  }, [conversationId])

  // Recarrega na abertura da conversa e ao terminar um turno (contagem do pill)
  useEffect(() => {
    if (!isStreaming) loadArtifacts()
  }, [isStreaming, conversationId, loadArtifacts])

  const handleToggleArtifacts = () => {
    const next = !artifactsOpen
    setArtifactsOpen(next)
    if (next) loadArtifacts()
  }

  const formatSize = (bytes: number): string => {
    if (bytes < 1024) return `${bytes} B`
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  }

  const formatModTime = (millis: number): string => {
    const d = new Date(millis)
    const now = new Date()
    const sameDay = d.toDateString() === now.toDateString()
    const hm = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
    return sameDay ? hm : `${String(d.getDate()).padStart(2, '0')}/${String(d.getMonth() + 1).padStart(2, '0')} ${hm}`
  }

  const PREVIEWABLE_EXTS = new Set([
    'png', 'jpg', 'jpeg', 'webp', 'gif', 'bmp', 'svg',
    'md', 'txt', 'log', 'json', 'xml', 'yaml', 'yml', 'toml',
    'py', 'js', 'ts', 'go', 'rs', 'java', 'c', 'cpp', 'h',
    'sh', 'html', 'css', 'sql', 'csv', 'ini', 'conf'
  ])

  const isPreviewable = (name: string): boolean => {
    const ext = name.split('.').pop()?.toLowerCase() || ''
    return PREVIEWABLE_EXTS.has(ext)
  }

  const [viewerArtifact, setViewerArtifact] = useState<Artifact | null>(null)

  // Menu de contexto (botão direito) sobre um artefato
  const [artifactMenu, setArtifactMenu] = useState<{ artifact: Artifact; x: number; y: number } | null>(null)
  const artifactMenuRef = useRef<HTMLDivElement>(null)
  const artifactsDropdownRef = useRef<HTMLDivElement>(null)

  // Toast de feedback (ex.: falha ao abrir arquivo/pasta)
  const [toast, setToast] = useState<string | null>(null)
  const toastTimerRef = useRef<number | null>(null)
  const showToast = (msg: string) => {
    if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current)
    setToast(msg)
    toastTimerRef.current = window.setTimeout(() => setToast(null), 3000)
  }

  const handleOpenArtifact = async (path: string) => {
    const ok = await openExternalURL(path)
    if (!ok) showToast('Não foi possível abrir o arquivo')
  }

  const handleRevealArtifact = async (path: string) => {
    const ok = await openArtifactFolder(path)
    if (!ok) showToast('Não foi possível abrir a pasta')
  }

  const handleArtifactItemClick = (artifact: Artifact) => {
    setArtifactMenu(null)
    if (artifact.isDir) {
      // Pasta: abre direto no gerenciador de arquivos do sistema
      void handleRevealArtifact(artifact.path)
      return
    }
    if (isPreviewable(artifact.name)) {
      setViewerArtifact(artifact)
    } else {
      void handleOpenArtifact(artifact.path)
    }
  }

  // Fecha o dropdown de artefatos ao clicar fora
  useEffect(() => {
    if (!artifactsOpen) return
    const close = (e: MouseEvent) => {
      if (artifactsDropdownRef.current && !artifactsDropdownRef.current.contains(e.target as Node)) {
        setArtifactsOpen(false)
      }
    }
    document.addEventListener('mousedown', close)
    return () => document.removeEventListener('mousedown', close)
  }, [artifactsOpen])

  // Fecha o menu de contexto ao clicar fora ou pressionar Escape
  useEffect(() => {
    if (!artifactMenu) return
    const close = (e: MouseEvent) => {
      if (artifactMenuRef.current && artifactMenuRef.current.contains(e.target as Node)) {
        return
      }
      setArtifactMenu(null)
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setArtifactMenu(null)
    }
    document.addEventListener('mousedown', close)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', close)
      document.removeEventListener('keydown', onKey)
    }
  }, [artifactMenu])
  const scrollRef = useRef<HTMLDivElement>(null)
  const scrollRafRef = useRef<number | null>(null)

  const handleScroll = useCallback(() => {
    const el = scrollRef.current
    if (!el) return
    const dist = el.scrollHeight - el.scrollTop - el.clientHeight
    isNearBottomRef.current = dist < 140
  }, [])

  const expandMessagesAnchored = useCallback((nextCount: number) => {
    const el = scrollRef.current
    const prevHeight = el ? el.scrollHeight : 0
    const prevTop = el ? el.scrollTop : 0
    setVisibleCount(nextCount)
    requestAnimationFrame(() => {
      if (el) {
        const delta = el.scrollHeight - prevHeight
        if (delta > 0) {
          el.scrollTop = prevTop + delta
        }
      }
    })
  }, [])

  const handleLoadMore = useCallback(() => {
    expandMessagesAnchored(visibleCount + VISIBLE_MESSAGES_STEP)
  }, [expandMessagesAnchored, visibleCount])

  const handleShowAll = useCallback(() => {
    expandMessagesAnchored(messages.length)
  }, [expandMessagesAnchored, messages.length])

  // Scroll automático em lote via rAF apenas quando o usuário está próximo ao rodapé
  useEffect(() => {
    if (!isNearBottomRef.current) return
    if (scrollRafRef.current !== null) return
    scrollRafRef.current = requestAnimationFrame(() => {
      scrollRafRef.current = null
      if (scrollRef.current && isNearBottomRef.current) {
        scrollRef.current.scrollTop = scrollRef.current.scrollHeight
      }
    })
  }, [messages, streamingText, streamingThought, activeToolCalls, pendingPermission, activePlan])

  useEffect(() => {
    return () => {
      if (scrollRafRef.current !== null) {
        cancelAnimationFrame(scrollRafRef.current)
      }
    }
  }, [])

  const userTurnIds = useMemo(
    () => visibleMessages.filter((m) => m.role === 'user').map((m) => ({ id: String(m.id), preview: m.content.slice(0, 48) })),
    [visibleMessages]
  )

  const scrollToTurn = (msgId: string) => {
    const el = document.getElementById(`msg-${msgId}`)
    if (el) {
      el.scrollIntoView({ behavior: 'smooth', block: 'start' })
    }
  }

  const hasVisiblePlan = Boolean(
    activePlan?.entries?.some((e) => e.status !== 'completed' && e.status !== 'done')
  )
  const showTurnNavigator = uiMode === 'complete' && userTurnIds.length >= 2
  const showTopStrip = hasVisiblePlan || showTurnNavigator

  return (
    <div
      style={{
        display: 'flex',
        flexDirection: 'column',
        flex: 1,
        height: '100%',
        position: 'relative',
        overflow: 'hidden'
      }}
    >
      {/* Faixa superior dedicada para TodoPanel e Turn Navigator (sem sobrepor mensagens nem colidir entre si) */}
      {showTopStrip && (
        <div
          style={{
            flexShrink: 0,
            width: '100%',
            padding: '10px 32px 6px 32px',
            borderBottom: '1px solid var(--border-subtle)',
            backgroundColor: 'var(--bg-app)',
            zIndex: 18
          }}
        >
          <div
            style={{
              maxWidth: 780,
              width: '100%',
              margin: '0 auto',
              display: 'flex',
              alignItems: 'flex-start',
              justifyContent: hasVisiblePlan ? 'space-between' : 'flex-end',
              gap: 12,
              flexWrap: 'wrap'
            }}
          >
            {hasVisiblePlan && <TodoPanel plan={activePlan} isStreaming={isStreaming} />}

            {showTurnNavigator && (
              <div
                style={{
                  flexShrink: 0,
                  display: 'flex',
                  alignItems: 'center',
                  gap: 4,
                  padding: '5px 10px',
                  borderRadius: 'var(--radius-md)',
                  backgroundColor: 'var(--bg-pill)',
                  border: '1px solid var(--border-card)',
                  fontSize: 11,
                  color: 'var(--text-muted)'
                }}
                title="Ir para turno do usuário"
              >
                <span>Turnos:</span>
                {userTurnIds.slice(-6).map((t, i) => (
                  <button
                    key={t.id}
                    type="button"
                    onClick={() => scrollToTurn(t.id)}
                    title={t.preview}
                    style={{
                      padding: '1px 6px',
                      borderRadius: 'var(--radius-sm)',
                      border: 'none',
                      backgroundColor: 'var(--bg-card)',
                      color: 'var(--text-secondary)',
                      fontSize: 11,
                      fontFamily: 'var(--font-mono)',
                      cursor: 'pointer'
                    }}
                  >
                    #{userTurnIds.length > 6 ? userTurnIds.length - 6 + i + 1 : i + 1}
                  </button>
                ))}
              </div>
            )}
          </div>
        </div>
      )}

      {/* Área de rolagem das mensagens */}
      <div
        ref={scrollRef}
        onScroll={handleScroll}
        style={{
          flex: 1,
          minHeight: 0,
          overflowY: 'auto',
          padding: `${showTopStrip ? 16 : 24}px 32px ${composerHeight + 28}px 32px`,
          width: '100%'
        }}
      >
        {/* Wrapper em fluxo block para evitar que WebKit/WebKit2GTK comprima cards com overflow:hidden em flex-column */}
        <div style={{ maxWidth: 780, width: '100%', margin: '0 auto' }}>
          {/* Pill de Artefatos + acesso ao modo completo (no modo completo o pill vive no Inspetor) */}
          {uiMode !== 'complete' && (
            <div
              style={{
                display: 'flex',
                justifyContent: 'flex-end',
                alignItems: 'flex-start',
                gap: 8,
                margin: '0 0 8px 0'
              }}
            >
              <div style={{ position: 'relative', display: 'flex', flexDirection: 'column', alignItems: 'flex-end' }}>
                <button
                  type="button"
                  onClick={handleToggleArtifacts}
                  title="Arquivos criados/modificados nesta conversa"
                  style={{
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 6,
                    padding: '5px 12px',
                    borderRadius: 14,
                    backgroundColor: 'var(--bg-pill)',
                    border: '1px solid var(--border-card)',
                    fontSize: 12,
                    fontWeight: 500,
                    color: 'var(--text-secondary)',
                    cursor: 'pointer'
                  }}
                >
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                    <FolderIcon size={12} />
                    {artifacts.length} artefato{artifacts.length === 1 ? '' : 's'}
                  </span>
                  <span
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      color: 'var(--text-muted)',
                      transform: artifactsOpen ? 'rotate(180deg)' : 'none'
                    }}
                  >
                    <ChevronDownIcon size={12} />
                  </span>
                </button>

                {artifactsOpen && (
                  <div
                    ref={artifactsDropdownRef}
                    style={{
                      position: 'absolute',
                      top: '100%',
                      right: 0,
                      zIndex: 30,
                      marginTop: 6,
                      width: 380,
                      maxWidth: '85vw',
                      borderRadius: 12,
                      backgroundColor: 'var(--bg-modal)',
                      border: '1px solid var(--border-card)',
                      boxShadow: '0 10px 30px rgba(0,0,0,0.45)',
                      overflow: 'hidden'
                    }}
                    onMouseDown={(e) => e.stopPropagation()}
                    onClick={(e) => e.stopPropagation()}
                  >
                    <div
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        padding: '8px 12px',
                        borderBottom: '1px solid var(--border-subtle)'
                      }}
                    >
                      <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>
                        Artefatos da conversa
                      </span>
                      <button
                        type="button"
                        onClick={loadArtifacts}
                        title="Atualizar lista"
                        style={{
                          display: 'inline-flex',
                          alignItems: 'center',
                          gap: 4,
                          padding: '3px 8px',
                          borderRadius: 10,
                          backgroundColor: 'transparent',
                          border: '1px solid var(--border-card)',
                          fontSize: 11,
                          color: 'var(--text-muted)',
                          cursor: loadingArtifacts ? 'wait' : 'pointer'
                        }}
                      >
                        <RefreshIcon size={12} className={loadingArtifacts ? 'animate-spin' : ''} />
                        Atualizar
                      </button>
                    </div>

                    <div style={{ maxHeight: 300, overflowY: 'auto' }}>
                      {artifacts.length === 0 ? (
                        <div style={{ padding: '24px 16px', textAlign: 'center', color: 'var(--text-muted)', fontSize: 12 }}>
                          Nenhum artefato detectado nesta conversa ainda.
                        </div>
                      ) : (
                        artifacts.map((a) => (
                          <button
                            key={a.path}
                            type="button"
                            onClick={() => handleArtifactItemClick(a)}
                            onContextMenu={(e) => {
                              e.preventDefault()
                              e.stopPropagation()
                              setArtifactMenu({ artifact: a, x: e.clientX, y: e.clientY })
                            }}
                            title={
                              a.isDir
                                ? 'Abrir pasta no sistema'
                                : `${a.path}
${isPreviewable(a.name) ? 'Clique para visualizar no app' : 'Clique para abrir no app padrão'}`
                            }
                            style={{
                              display: 'flex',
                              alignItems: 'center',
                              gap: 8,
                              width: '100%',
                              padding: '7px 12px',
                              border: 'none',
                              borderBottom: '1px solid var(--border-subtle)',
                              backgroundColor: 'transparent',
                              color: 'var(--text-primary)',
                              fontSize: 12,
                              cursor: 'pointer',
                              textAlign: 'left'
                            }}
                          >
                            <span style={{ flexShrink: 0, display: 'inline-flex', alignItems: 'center' }}>
                              {a.isDir ? <FolderIcon size={13} color="var(--accent-blue)" /> : artifactIcon(a.name)}
                            </span>
                            <span style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                              {a.isDir ? `${a.name}/` : a.name}
                            </span>
                            {!a.isDir && (
                              <span style={{ color: 'var(--text-muted)', flexShrink: 0, fontSize: 11 }}>{formatSize(a.size)}</span>
                            )}
                            <span style={{ color: 'var(--text-muted)', flexShrink: 0, fontSize: 11 }}>{formatModTime(a.modified)}</span>
                          </button>
                        ))
                      )}
                    </div>

                    <div style={{ padding: '6px 12px', fontSize: 11, color: 'var(--text-muted)' }}>
                      Clique para abrir • Botão direito para opções (pasta, copiar caminho)
                    </div>
                  </div>
                )}
              </div>
              {onToggleUIMode && (
                <button
                  type="button"
                  onClick={onToggleUIMode}
                  title="Alternar para o modo completo"
                  style={{
                    fontSize: 12,
                    color: 'var(--text-muted)',
                    background: 'transparent',
                    border: 'none',
                    cursor: 'pointer',
                    padding: '2px 4px'
                  }}
                >
                  Modo completo
                </button>
              )}
            </div>
          )}

          <MessageHistoryList
            visibleMessages={visibleMessages}
            hiddenCount={hiddenCount}
            onLoadMore={handleLoadMore}
            onShowAll={handleShowAll}
            onRespondPermission={onRespondPermission}
            onRegenerate={onRegenerate}
            onEditMessage={onEditMessage}
            isStreaming={isStreaming}
            conversationTitle={conversationTitle}
            redirectUrls={redirectUrls}
            cwd={cwd}
          />

          {/* Indicador de trabalho: enquanto o agente não produziu nada visível */}
          {isStreaming && !streamingText && !streamingThought && activeToolCalls.length === 0 && !activePlan && (
            <WorkingIndicator />
          )}

          {/* Linha única de atividade ao vivo (pensando / executando) no lugar
              dos cards completos de raciocínio e tool calls */}
          <LiveActivityRow thought={streamingThought} activeToolCalls={activeToolCalls} />

          {activeSubagents.length > 0 && <SubagentPanel subagents={activeSubagents} />}

          {streamingText && (
            <div className="msg-row" style={{ margin: '20px 0', width: '100%' }}>
              <div className="selectable">
                <MarkdownRenderer content={streamingText} cwd={cwd} />
              </div>
            </div>
          )}
        </div>
      </div>

      {/* Barra de Prompt fixa no rodapé com gradiente suave */}
      <div
        ref={composerRef}
        style={{
          position: 'absolute',
          bottom: 0,
          left: 0,
          right: 0,
          padding: '16px 24px 24px 24px',
          background: 'linear-gradient(to top, var(--bg-app) 70%, transparent 100%)',
          display: 'flex',
          justifyContent: 'center',
          pointerEvents: 'none',
          zIndex: 10
        }}
      >
        <div style={{ width: '100%', maxWidth: 812, pointerEvents: 'auto' }}>
          <PromptBar
            draftResetKey={draftResetKey}
            onSend={onSend}
            onCancel={onCancel}
            isStreaming={isStreaming}
            models={models}
            selectedModelId={selectedModelId}
            onSelectModel={onSelectModel}
            modes={modes}
            selectedModeId={selectedModeId}
            onSelectMode={onSelectMode}
            files={files}
            onAddFiles={onAddFiles}
            onRemoveFile={onRemoveFile}
            cwd={cwd}
            locked={locked}
            onLogin={onLogin}
            loginPending={loginPending}
            authError={authError}
            isNativeEngine={isNativeEngine}
            planActive={planActive}
            onTogglePlanMode={onTogglePlanMode}
            contextUsage={contextUsage}
            onCompact={onCompact}
            uiMode={uiMode}
            reasoningEffort={reasoningEffort}
            onSelectReasoningEffort={onSelectReasoningEffort}
            conversationId={conversationId}
            showPlanUsage
          />
        </div>
      </div>

      {viewerArtifact && (
        <ArtifactViewerModal
          artifact={viewerArtifact}
          onClose={() => setViewerArtifact(null)}
        />
      )}

      {/* Menu de contexto dos artefatos */}
      {artifactMenu && (
        <div
          ref={artifactMenuRef}
          style={{
            position: 'fixed',
            left: Math.min(artifactMenu.x, window.innerWidth - 230),
            top: Math.min(artifactMenu.y, window.innerHeight - 130),
            zIndex: 10000,
            minWidth: 210,
            backgroundColor: 'var(--bg-modal)',
            border: '1px solid var(--border-card)',
            borderRadius: 10,
            boxShadow: '0 10px 30px rgba(0,0,0,0.45)',
            padding: 4,
            display: 'flex',
            flexDirection: 'column'
          }}
          onMouseDown={(e) => e.stopPropagation()}
          onClick={(e) => e.stopPropagation()}
        >
          <button
            type="button"
            onClick={() => handleArtifactItemClick(artifactMenu.artifact)}
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 8,
              padding: '7px 10px',
              border: 'none',
              borderRadius: 6,
              backgroundColor: 'transparent',
              color: 'var(--text-primary)',
              fontSize: 12,
              textAlign: 'left',
              cursor: 'pointer'
            }}
            onMouseEnter={(e) => { e.currentTarget.style.backgroundColor = 'var(--bg-pill)' }}
            onMouseLeave={(e) => { e.currentTarget.style.backgroundColor = 'transparent' }}
          >
            {artifactIcon(artifactMenu.artifact.name)} Abrir no app padrão
          </button>
          <button
            type="button"
            onClick={() => {
              setArtifactMenu(null)
              void handleRevealArtifact(artifactMenu.artifact.path)
            }}
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 8,
              padding: '7px 10px',
              border: 'none',
              borderRadius: 6,
              backgroundColor: 'transparent',
              color: 'var(--text-primary)',
              fontSize: 12,
              textAlign: 'left',
              cursor: 'pointer'
            }}
            onMouseEnter={(e) => { e.currentTarget.style.backgroundColor = 'var(--bg-pill)' }}
            onMouseLeave={(e) => { e.currentTarget.style.backgroundColor = 'transparent' }}
          >
            <FolderIcon size={13} color="var(--text-secondary)" />
            Abrir na pasta
          </button>
          <button
            type="button"
            onClick={() => {
              const p = artifactMenu.artifact.path
              setArtifactMenu(null)
              void copyToClipboard(p)
              showToast('Caminho copiado!')
            }}
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 8,
              padding: '7px 10px',
              border: 'none',
              borderRadius: 6,
              backgroundColor: 'transparent',
              color: 'var(--text-primary)',
              fontSize: 12,
              textAlign: 'left',
              cursor: 'pointer'
            }}
            onMouseEnter={(e) => { e.currentTarget.style.backgroundColor = 'var(--bg-pill)' }}
            onMouseLeave={(e) => { e.currentTarget.style.backgroundColor = 'transparent' }}
          >
            <CopyIcon size={13} color="var(--text-secondary)" />
            Copiar caminho
          </button>
        </div>
      )}

      {/* Toast de feedback */}
      {toast && (
        <div
          style={{
            position: 'fixed',
            bottom: 24,
            left: '50%',
            transform: 'translateX(-50%)',
            zIndex: 10001,
            padding: '8px 16px',
            borderRadius: 12,
            backgroundColor: 'var(--bg-modal)',
            border: '1px solid var(--border-card)',
            boxShadow: '0 8px 24px rgba(0,0,0,0.45)',
            color: 'var(--text-primary)',
            fontSize: 12,
            whiteSpace: 'nowrap'
          }}
        >
          {toast}
        </div>
      )}
    </div>
  )
}
