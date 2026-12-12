import React, { useState, useEffect, useCallback } from 'react'
import { ExecutionMode, Model, TelegramStatus } from '../types'
import {
  cleanupTelegramAttachments,
  deleteTelegramChat,
  fetchModels,
  fetchTelegramStatus,
  generateTelegramPairingCode,
  testTelegramChat,
  updateTelegramChat,
  updateTelegramConfig,
  wsManager
} from '../api'
import { CheckIcon, CopyIcon, FolderIcon, RefreshIcon, SpinnerIcon, TrashIcon } from './icons'

interface TelegramBotTabProps {
  defaultCwd?: string
}

export const TelegramBotTab: React.FC<TelegramBotTabProps> = ({ defaultCwd = '' }) => {
  const [status, setStatus] = useState<TelegramStatus | null>(null)
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [pairingBusy, setPairingBusy] = useState(false)
  const [copied, setCopied] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [feedback, setFeedback] = useState<string | null>(null)

  const [enabled, setEnabled] = useState(false)
  const [tokenInput, setTokenInput] = useState('')
  const [cwdInput, setCwdInput] = useState(defaultCwd)
  const [execMode, setExecMode] = useState<ExecutionMode>('ask')
  const [defaultModelValue, setDefaultModelValue] = useState('')
  const [models, setModels] = useState<Model[]>([])
  const [testingChatId, setTestingChatId] = useState<number | null>(null)
  const [savingChatId, setSavingChatId] = useState<number | null>(null)
  const [cleaningAttachments, setCleaningAttachments] = useState(false)
  const [chatCwdDrafts, setChatCwdDrafts] = useState<Record<number, string>>({})

  const syncFromStatus = useCallback((st: TelegramStatus) => {
    setStatus(st)
    setEnabled(st.enabled)
    setCwdInput(st.defaultCwd || defaultCwd)
    setExecMode(st.defaultExecutionMode || 'ask')
    setDefaultModelValue(st.defaultModel || '')
    setChatCwdDrafts((prev) => {
      const next: Record<number, string> = { ...prev }
      for (const c of st.chats || []) {
        if (next[c.chatId] === undefined) {
          next[c.chatId] = c.defaultCwd || ''
        }
      }
      return next
    })
  }, [defaultCwd])

  const loadStatus = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      const st = await fetchTelegramStatus()
      syncFromStatus(st)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao carregar status do bot')
    } finally {
      setLoading(false)
    }
  }, [syncFromStatus])

  useEffect(() => {
    void loadStatus()
    void fetchModels().then(setModels).catch(() => setModels([]))
    const unsub = wsManager.subscribe((ev) => {
      if (ev.type === 'telegram_status' && ev.telegram) {
        syncFromStatus(ev.telegram)
      }
    })
    return () => unsub()
  }, [loadStatus, syncFromStatus])

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setError(null)
    try {
      const next = await updateTelegramConfig({
        enabled,
        botToken: tokenInput.trim() || undefined,
        defaultCwd: cwdInput.trim(),
        defaultExecutionMode: execMode,
        modelId: defaultModelValue
      })
      setTokenInput('')
      syncFromStatus(next)
      setFeedback('Configuração do bot salva!')
      setTimeout(() => setFeedback(null), 3000)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao salvar configuração')
    } finally {
      setSaving(false)
    }
  }

  const handleClearToken = async () => {
    if (!window.confirm('Remover o token salvo e desconectar o bot?')) return
    setSaving(true)
    try {
      const next = await updateTelegramConfig({ enabled: false, clearToken: true })
      syncFromStatus(next)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao remover token')
    } finally {
      setSaving(false)
    }
  }

  const handleGenerateCode = async () => {
    setPairingBusy(true)
    setError(null)
    try {
      await generateTelegramPairingCode()
      await loadStatus()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao gerar código')
    } finally {
      setPairingBusy(false)
    }
  }

  const handleCopyCode = (code: string) => {
    void navigator.clipboard.writeText(`/vincular ${code}`)
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }

  const handlePickFolder = async () => {
    const dir = await window.go?.main?.App?.SelectDirectory?.()
    if (dir) setCwdInput(dir)
  }

  const handleRevokeChat = async (chatId: number) => {
    if (!window.confirm(`Revogar acesso do chat ${chatId}?`)) return
    try {
      await deleteTelegramChat(chatId)
      await loadStatus()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao revogar chat')
    }
  }

  const handleTestChat = async (chatId: number) => {
    setTestingChatId(chatId)
    setError(null)
    try {
      await testTelegramChat(chatId)
      setFeedback(`Mensagem de teste enviada para chat ${chatId}!`)
      setTimeout(() => setFeedback(null), 3000)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao enviar teste')
    } finally {
      setTestingChatId(null)
    }
  }

  const handleUpdateChat = async (
    chatId: number,
    payload: { defaultCwd?: string; executionMode?: ExecutionMode },
  ) => {
    setSavingChatId(chatId)
    setError(null)
    try {
      const next = await updateTelegramChat(chatId, payload)
      syncFromStatus(next)
      if (payload.defaultCwd !== undefined) {
        setChatCwdDrafts((prev) => ({ ...prev, [chatId]: payload.defaultCwd || '' }))
      }
      setFeedback(`Preferências do chat ${chatId} atualizadas!`)
      setTimeout(() => setFeedback(null), 2500)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao atualizar chat')
    } finally {
      setSavingChatId(null)
    }
  }

  const handlePickChatFolder = async (chatId: number) => {
    const dir = await window.go?.main?.App?.SelectDirectory?.()
    if (dir) {
      setChatCwdDrafts((prev) => ({ ...prev, [chatId]: dir }))
      await handleUpdateChat(chatId, { defaultCwd: dir })
    }
  }

  const handleCleanupAttachments = async (all: boolean) => {
    if (all && !window.confirm('Remover todos os anexos temporários do Telegram no disco?')) return
    setCleaningAttachments(true)
    setError(null)
    try {
      const res = await cleanupTelegramAttachments(all)
      setFeedback(`${res.removed} anexo(s) removido(s) (${formatBytes(res.freedBytes)} liberados).`)
      setTimeout(() => setFeedback(null), 3500)
      await loadStatus()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao limpar anexos')
    } finally {
      setCleaningAttachments(false)
    }
  }

  const formatBytes = (bytes: number) => {
    if (!bytes || bytes <= 0) return '0 B'
    if (bytes < 1024) return `${bytes} B`
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  }

  const badgeColor = status?.connected
    ? 'var(--status-completed)'
    : status?.lastError
    ? 'var(--status-failed)'
    : 'var(--text-muted)'

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14, overflowY: 'auto', flex: 1 }}>
      {/* Banner de status */}
      <div
        style={{
          padding: 12,
          borderRadius: 10,
          backgroundColor: 'var(--bg-sidebar)',
          border: '1px solid var(--border-subtle)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 10
        }}
      >
        <div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
              Acesso Remoto via Telegram
            </span>
            <span style={{ fontSize: 11, fontWeight: 600, color: badgeColor }}>
              {status?.connected
                ? `● Conectado (@${status.botUsername})`
                : status?.enabled
                ? '● Desconectado'
                : '● Desativado'}
            </span>
          </div>
          <div style={{ fontSize: 12, color: 'var(--text-muted)', marginTop: 2 }}>
            Opere o Gemini Desktop pelo celular via long polling (sem abrir portas) e troque fotos, áudios/voz, vídeos, PDFs e documentos nos dois sentidos.
          </div>
          {status?.lastError && (
            <div style={{ fontSize: 11, color: 'var(--status-failed)', marginTop: 4 }}>
              Erro: {status.lastError}
            </div>
          )}
        </div>
        <button
          type="button"
          onClick={() => void loadStatus()}
          title="Atualizar status"
          style={{
            padding: '6px 10px',
            borderRadius: 8,
            border: '1px solid var(--border-subtle)',
            backgroundColor: 'var(--bg-pill)',
            color: 'var(--text-secondary)',
            cursor: 'pointer'
          }}
        >
          {loading ? <SpinnerIcon size={14} /> : <RefreshIcon size={14} />}
        </button>
      </div>

      {error && (
        <div style={{ padding: '8px 12px', borderRadius: 8, backgroundColor: 'rgba(234,67,53,0.12)', color: 'var(--status-failed)', fontSize: 12 }}>
          {error}
        </div>
      )}
      {feedback && (
        <div style={{ padding: '8px 12px', borderRadius: 8, backgroundColor: 'rgba(52,168,83,0.12)', color: 'var(--status-completed)', fontSize: 12 }}>
          {feedback}
        </div>
      )}

      {/* Formulário de configuração */}
      <form
        onSubmit={handleSave}
        style={{
          padding: 14,
          borderRadius: 12,
          backgroundColor: 'var(--bg-sidebar)',
          border: '1px solid var(--border-subtle)',
          display: 'flex',
          flexDirection: 'column',
          gap: 10
        }}
      >
        <label style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', cursor: 'pointer' }}>
          <span style={{ fontSize: 13, fontWeight: 500, color: 'var(--text-primary)' }}>
            Ativar bot do Telegram ao iniciar
          </span>
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        </label>

        <div>
          <label style={{ fontSize: 11, color: 'var(--text-muted)', display: 'block', marginBottom: 4 }}>
            Token do Bot (@BotFather) {status?.hasToken && `(salvo: ${status.tokenPreview})`}
          </label>
          <div style={{ display: 'flex', gap: 6 }}>
            <input
              type="password"
              placeholder={status?.hasToken ? 'Deixe vazio para manter o token atual' : 'Cole aqui o token do @BotFather'}
              value={tokenInput}
              onChange={(e) => setTokenInput(e.target.value)}
              style={{
                flex: 1,
                padding: '7px 10px',
                borderRadius: 8,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-app)',
                color: 'var(--text-primary)',
                fontSize: 12,
                fontFamily: 'var(--font-mono)'
              }}
            />
            {status?.hasToken && (
              <button
                type="button"
                onClick={handleClearToken}
                style={{
                  padding: '7px 10px',
                  borderRadius: 8,
                  border: '1px solid var(--border-subtle)',
                  backgroundColor: 'transparent',
                  color: 'var(--status-failed)',
                  fontSize: 12,
                  cursor: 'pointer'
                }}
              >
                Limpar
              </button>
            )}
          </div>
        </div>

        <div style={{ display: 'grid', gridTemplateColumns: '1fr 170px', gap: 8 }}>
          <div>
            <label style={{ fontSize: 11, color: 'var(--text-muted)', display: 'block', marginBottom: 4 }}>
              Workspace padrão do bot
            </label>
            <div style={{ display: 'flex', gap: 6 }}>
              <input
                type="text"
                placeholder="Caminho da pasta padrão"
                value={cwdInput}
                onChange={(e) => setCwdInput(e.target.value)}
                style={{
                  flex: 1,
                  padding: '7px 10px',
                  borderRadius: 8,
                  border: '1px solid var(--border-subtle)',
                  backgroundColor: 'var(--bg-app)',
                  color: 'var(--text-primary)',
                  fontSize: 12,
                  fontFamily: 'var(--font-mono)'
                }}
              />
              <button
                type="button"
                onClick={handlePickFolder}
                style={{
                  padding: '7px 10px',
                  borderRadius: 8,
                  border: '1px solid var(--border-subtle)',
                  backgroundColor: 'var(--bg-pill)',
                  color: 'var(--text-primary)',
                  fontSize: 12,
                  cursor: 'pointer'
                }}
              >
                <FolderIcon size={13} />
              </button>
            </div>
          </div>

          <div>
            <label style={{ fontSize: 11, color: 'var(--text-muted)', display: 'block', marginBottom: 4 }}>
              Modo padrão
            </label>
            <select
              value={execMode}
              onChange={(e) => setExecMode(e.target.value as ExecutionMode)}
              style={{
                width: '100%',
                padding: '7px 10px',
                borderRadius: 8,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-app)',
                color: 'var(--text-primary)',
                fontSize: 12
              }}
            >
              <option value="ask">ask (botões no Telegram)</option>
              <option value="full">full (acesso completo)</option>
              <option value="total">total (auto-aprovar)</option>
            </select>
          </div>
        </div>

        <div>
          <label style={{ fontSize: 11, color: 'var(--text-muted)', display: 'block', marginBottom: 4 }}>
            Modelo padrão do bot
          </label>
          <select
            value={defaultModelValue}
            onChange={(e) => setDefaultModelValue(e.target.value)}
            style={{
              width: '100%',
              padding: '7px 10px',
              borderRadius: 8,
              border: '1px solid var(--border-subtle)',
              backgroundColor: 'var(--bg-app)',
              color: 'var(--text-primary)',
              fontSize: 12
            }}
          >
            <option value="">Padrão do provedor ativo</option>
            {defaultModelValue && !models.some((m) => m.id === defaultModelValue) && (
              <option value={defaultModelValue}>{defaultModelValue} (indisponível)</option>
            )}
            {models.map((m) => (
              <option key={m.id} value={m.id}>{m.name || m.id}</option>
            ))}
          </select>
          <span style={{ fontSize: 11, color: 'var(--text-muted)', display: 'block', marginTop: 4, lineHeight: 1.35 }}>
            Usado nos turnos do Telegram quando o chat não escolheu um modelo com /modelo. Vazio segue o modelo do motor ativo.
          </span>
        </div>

        <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
          <button
            type="submit"
            disabled={saving}
            style={{
              padding: '7px 16px',
              borderRadius: 8,
              border: 'none',
              backgroundColor: 'var(--accent-blue)',
              color: '#fff',
              fontSize: 12,
              fontWeight: 600,
              cursor: saving ? 'not-allowed' : 'pointer'
            }}
          >
            {saving ? 'Salvando...' : 'Salvar e aplicar'}
          </button>
        </div>
      </form>

      {/* Pareamento seguro */}
      <div
        style={{
          padding: 14,
          borderRadius: 12,
          backgroundColor: 'var(--bg-sidebar)',
          border: '1px solid var(--border-subtle)',
          display: 'flex',
          flexDirection: 'column',
          gap: 10
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
          <div>
            <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
              Pareamento Seguro (Allowlist)
            </div>
            <div style={{ fontSize: 12, color: 'var(--text-muted)' }}>
              Contas desconhecidas são bloqueadas automaticamente até você enviar um código de uso único.
            </div>
          </div>
          <button
            type="button"
            onClick={handleGenerateCode}
            disabled={pairingBusy}
            style={{
              padding: '6px 12px',
              borderRadius: 8,
              border: '1px solid var(--border-subtle)',
              backgroundColor: 'var(--bg-pill)',
              color: 'var(--text-primary)',
              fontSize: 12,
              fontWeight: 600,
              cursor: pairingBusy ? 'not-allowed' : 'pointer',
              flexShrink: 0
            }}
          >
            {pairingBusy ? 'Gerando...' : 'Gerar código'}
          </button>
        </div>

        {status?.pairingCode && (
          <div
            style={{
              padding: 10,
              borderRadius: 8,
              backgroundColor: 'var(--bg-app)',
              border: '1px solid rgba(59,130,246,0.35)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 10
            }}
          >
            <div>
              <div style={{ fontSize: 11, color: 'var(--text-muted)' }}>
                Envie este comando no chat com o bot (expira em 10 min):
              </div>
              <code style={{ fontSize: 14, fontWeight: 700, color: 'var(--accent-blue)' }}>
                /vincular {status.pairingCode}
              </code>
            </div>
            <button
              type="button"
              onClick={() => handleCopyCode(status.pairingCode!)}
              style={{
                padding: '6px 10px',
                borderRadius: 6,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-pill)',
                color: 'var(--text-primary)',
                fontSize: 12,
                cursor: 'pointer',
                display: 'flex',
                alignItems: 'center',
                gap: 4
              }}
            >
              {copied ? <CheckIcon size={13} /> : <CopyIcon size={13} />}
              <span>{copied ? 'Copiado' : 'Copiar'}</span>
            </button>
          </div>
        )}
      </div>

      {/* Chats vinculados */}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
          Chats Autorizados ({status?.chats?.length || 0})
        </div>
        {!status?.chats || status.chats.length === 0 ? (
          <div style={{ fontSize: 12, color: 'var(--text-muted)', padding: '10px 0' }}>
            Nenhum chat do Telegram vinculado ainda.
          </div>
        ) : (
          status.chats.map((c) => {
            const draftCwd = chatCwdDrafts[c.chatId] ?? c.defaultCwd ?? ''
            const busyChat = savingChatId === c.chatId
            return (
              <div
                key={c.chatId}
                style={{
                  padding: '10px 12px',
                  borderRadius: 8,
                  backgroundColor: 'var(--bg-sidebar)',
                  border: '1px solid var(--border-subtle)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 8
                }}
              >
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
                  <div style={{ minWidth: 0 }}>
                    <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                      {c.firstName || 'Usuário'} {c.username ? `(@${c.username})` : ''}
                    </div>
                    <div style={{ fontSize: 11, color: 'var(--text-muted)', fontFamily: 'var(--font-mono)' }}>
                      chat_id: {c.chatId}{c.modelId ? ` · modelo: ${c.modelId}` : ''}
                    </div>
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                    <button
                      type="button"
                      disabled={!status?.connected || testingChatId === c.chatId}
                      onClick={() => void handleTestChat(c.chatId)}
                      title="Enviar mensagem de teste neste chat"
                      style={{
                        padding: '5px 9px',
                        borderRadius: 6,
                        border: '1px solid var(--border-subtle)',
                        backgroundColor: 'transparent',
                        color: 'var(--text-primary)',
                        fontSize: 11,
                        cursor: !status?.connected ? 'not-allowed' : 'pointer',
                        opacity: !status?.connected ? 0.5 : 1,
                        display: 'flex',
                        alignItems: 'center',
                        gap: 4
                      }}
                    >
                      {testingChatId === c.chatId ? <SpinnerIcon size={12} /> : null}
                      <span>Testar</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleRevokeChat(c.chatId)}
                      title="Revogar acesso"
                      style={{
                        padding: '5px 9px',
                        borderRadius: 6,
                        border: '1px solid rgba(234,67,53,0.3)',
                        backgroundColor: 'transparent',
                        color: 'var(--status-failed)',
                        fontSize: 11,
                        cursor: 'pointer',
                        display: 'flex',
                        alignItems: 'center',
                        gap: 4
                      }}
                    >
                      <TrashIcon size={13} />
                      <span>Revogar</span>
                    </button>
                  </div>
                </div>

                {/* Preferências por chat: modo + workspace */}
                <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                  <select
                    aria-label={`Modo do chat ${c.chatId}`}
                    value={c.executionMode}
                    disabled={busyChat}
                    onChange={(e) =>
                      void handleUpdateChat(c.chatId, { executionMode: e.target.value as ExecutionMode })
                    }
                    style={{
                      padding: '4px 8px',
                      borderRadius: 6,
                      border: '1px solid var(--border-subtle)',
                      backgroundColor: 'var(--bg-app)',
                      color: 'var(--text-primary)',
                      fontSize: 11
                    }}
                  >
                    <option value="ask">Modo: Ask</option>
                    <option value="full">Modo: Full</option>
                    <option value="total">Modo: Total</option>
                  </select>

                  <input
                    type="text"
                    value={draftCwd}
                    onChange={(e) => setChatCwdDrafts((prev) => ({ ...prev, [c.chatId]: e.target.value }))}
                    placeholder="Workspace padrão do bot"
                    style={{
                      flex: 1,
                      minWidth: 140,
                      padding: '4px 8px',
                      borderRadius: 6,
                      border: '1px solid var(--border-subtle)',
                      backgroundColor: 'var(--bg-app)',
                      color: 'var(--text-primary)',
                      fontSize: 11,
                      fontFamily: 'var(--font-mono)'
                    }}
                  />
                  <button
                    type="button"
                    disabled={busyChat}
                    onClick={() => void handlePickChatFolder(c.chatId)}
                    title="Escolher pasta"
                    style={{
                      padding: '4px 8px',
                      borderRadius: 6,
                      border: '1px solid var(--border-subtle)',
                      backgroundColor: 'var(--bg-app)',
                      color: 'var(--text-secondary)',
                      fontSize: 11,
                      cursor: 'pointer',
                      display: 'flex',
                      alignItems: 'center'
                    }}
                  >
                    <FolderIcon size={13} />
                  </button>
                  {draftCwd !== (c.defaultCwd || '') && (
                    <button
                      type="button"
                      disabled={busyChat}
                      onClick={() => void handleUpdateChat(c.chatId, { defaultCwd: draftCwd.trim() })}
                      style={{
                        padding: '4px 9px',
                        borderRadius: 6,
                        border: 'none',
                        backgroundColor: 'var(--accent)',
                        color: '#fff',
                        fontSize: 11,
                        cursor: 'pointer'
                      }}
                    >
                      Salvar
                    </button>
                  )}
                </div>
              </div>
            )
          })
        )}
      </div>

      {/* Higiene de anexos recebidos */}
      <div
        style={{
          padding: '10px 12px',
          borderRadius: 8,
          backgroundColor: 'var(--bg-sidebar)',
          border: '1px solid var(--border-subtle)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 10,
          flexWrap: 'wrap'
        }}
      >
        <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
          <strong>Anexos recebidos:</strong> {status?.attachmentsCount ?? 0} arquivo(s) ·{' '}
          {formatBytes(status?.attachmentsBytes ?? 0)}
          <span style={{ color: 'var(--text-muted)', marginLeft: 6 }}>(limpeza automática &gt;7 dias)</span>
        </div>
        <div style={{ display: 'flex', gap: 6 }}>
          <button
            type="button"
            disabled={cleaningAttachments}
            onClick={() => void handleCleanupAttachments(false)}
            style={{
              padding: '5px 9px',
              borderRadius: 6,
              border: '1px solid var(--border-subtle)',
              backgroundColor: 'transparent',
              color: 'var(--text-secondary)',
              fontSize: 11,
              cursor: 'pointer'
            }}
          >
            Limpar &gt;7d
          </button>
          <button
            type="button"
            disabled={cleaningAttachments || (status?.attachmentsCount ?? 0) === 0}
            onClick={() => void handleCleanupAttachments(true)}
            style={{
              padding: '5px 9px',
              borderRadius: 6,
              border: '1px solid rgba(234,67,53,0.3)',
              backgroundColor: 'transparent',
              color: 'var(--status-failed)',
              fontSize: 11,
              cursor: (status?.attachmentsCount ?? 0) === 0 ? 'not-allowed' : 'pointer',
              opacity: (status?.attachmentsCount ?? 0) === 0 ? 0.5 : 1
            }}
          >
            Limpar tudo
          </button>
        </div>
      </div>
    </div>
  )
}
