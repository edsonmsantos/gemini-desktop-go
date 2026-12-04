import React, { useState, useEffect, useCallback, useRef } from 'react'
import { Sidebar } from './components/Sidebar'
import { WelcomeView } from './components/WelcomeView'
import { ChatView } from './components/ChatView'
import { SettingsModal } from './components/SettingsModal'
import { NewConversationModal } from './components/NewConversationModal'
import { PermissionDialog } from './components/PermissionDialog'
import { BrowserApprovalModal } from './components/BrowserApprovalModal'
import { CommandCenterModal } from './components/CommandCenterModal'
import { OnboardingModal } from './components/OnboardingModal'
import { UpdateBanner } from './components/UpdateBanner'
import { LicenseGate } from './components/LicenseGate'
import {
  fetchAgentInfo,
  fetchAgentAuth,
  fetchLicense,
  refreshLicense,
  loginAgent,
  AgentNotAuthenticatedError,
  waitForSessionToken,
  fetchOnboardingStatus,
  fetchModels,
  fetchWorkspaces,
  fetchConversations,
  fetchConversation,
  fetchCapabilities,
  setConversationMode,
  createConversation,
  patchConversation,
  deleteConversation,
  sendPrompt,
  resumeConversation,
  regenerateConversation,
  respondPermission,
  cancelTurn,
  fetchBrowserStatus,
  fetchBrowserApprovals,
  resolveBrowserApproval,
  installUpdate,
  fetchUpdaterStatus,
  wsManager
} from './api'
import {
  AgentInfo,
  AgentAuthStatus,
  BrowserApproval,
  Conversation,
  Message,
  Model,
  ModesInfo,
  PermissionRequest,
  Plan,
  LicenseStatus,
  SettingsTab,
  ToolCall,
  UpdateInfo,
  Workspace,
  WSEvent
} from './types'

export const App: React.FC = () => {
  // Tema dual (padrão 'dark')
  const [theme, setTheme] = useState<'dark' | 'light'>(() => {
    return (localStorage.getItem('gemini_theme') as 'dark' | 'light') || 'dark'
  })

  // Dados do backend
  const [agentInfo, setAgentInfo] = useState<AgentInfo | null>(null)
  const [agentAuth, setAgentAuth] = useState<AgentAuthStatus | null>(null)
  const [isLoggingIn, setIsLoggingIn] = useState<boolean>(false)
  const [agentAuthError, setAgentAuthError] = useState<string | null>(null)
  const [license, setLicense] = useState<LicenseStatus | null>(null)
  const [licenseRefreshing, setLicenseRefreshing] = useState<boolean>(false)
  const [licenseError, setLicenseError] = useState<string | null>(null)
  const [models, setModels] = useState<Model[]>([])
  const [selectedModelId, setSelectedModelId] = useState<string>('')
  const [workspaces, setWorkspaces] = useState<Workspace[]>([])
  const [selectedCwd, setSelectedCwd] = useState<string>('')
  const [conversations, setConversations] = useState<Conversation[]>([])
  // IDs temporários para mensagens otimistas: únicos mesmo no mesmo tick
// (Date.now() puro colide; hack "-1" também)
let tempIdCounter = 0
const makeTempId = (): string => `tmp-${Date.now()}-${(++tempIdCounter).toString(36)}`

const [activeConversationId, setActiveConversationId] = useState<string | null>(null)
  const [activeSessionId, setActiveSessionId] = useState<string>('')
  const [activeModes, setActiveModes] = useState<ModesInfo | null>(null)
  const [selectedModeId, setSelectedModeId] = useState<string>('')
  const [processingConversationIds, setProcessingConversationIds] = useState<Set<string>>(new Set())

  // Mensagens, Arquivos e Streaming
  const [messages, setMessages] = useState<Message[]>([])
  const [draftResetKey, setDraftResetKey] = useState<number>(0)
  const [attachedFiles, setAttachedFiles] = useState<string[]>([])
  const [isStreaming, setIsStreaming] = useState<boolean>(false)
  const [streamingText, setStreamingText] = useState<string>('')
  const [streamingThought, setStreamingThought] = useState<string>('')
  const [activeToolCalls, setActiveToolCalls] = useState<ToolCall[]>([])
  const [pendingPermission, setPendingPermission] = useState<PermissionRequest | null>(null)
  const [activePlan, setActivePlan] = useState<Plan | null>(null)

  // Modais de UI
  const [isSettingsOpen, setIsSettingsOpen] = useState<boolean>(false)
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('general')
  const [isNewConvModalOpen, setIsNewConvModalOpen] = useState<boolean>(false)
  const [isCommandCenterOpen, setIsCommandCenterOpen] = useState<boolean>(false)
  const [isOnboardingOpen, setIsOnboardingOpen] = useState<boolean>(false)
  const [serverPort, setServerPort] = useState<number>(8399)
  const [agentCmd, setAgentCmd] = useState<string>('')

  // Aprovações da Ponte do Navegador (Modo Ask)
  const [browserApprovals, setBrowserApprovals] = useState<BrowserApproval[]>([])
  const [browserApprovalsPending, setBrowserApprovalsPending] = useState<number>(0)

  // Auto-Atualização
  const [availableUpdate, setAvailableUpdate] = useState<UpdateInfo | null>(null)
  const [updateStatus, setUpdateStatus] = useState<'idle' | 'checking' | 'downloading' | 'ready' | 'error'>('idle')
  const [isInstallingUpdate, setIsInstallingUpdate] = useState<boolean>(false)

  // Drag & drop nativo (Wails ≥ v2.16): caminhos absolutos dos arquivos soltos
  useEffect(() => {
    const rt = window.runtime as { OnFileDrop?: (cb: (x: number, y: number, paths: string[]) => void, useDropTarget?: boolean) => void } | undefined
    if (!rt?.OnFileDrop) return
    rt.OnFileDrop((_x: number, _y: number, paths: string[]) => {
      if (!paths || paths.length === 0) return
      setAttachedFiles((prev) => {
        const combined = [...prev]
        for (const f of paths) {
          if (!combined.includes(f) && combined.length < 10) combined.push(f)
        }
        return combined
      })
    }, true) // useDropTarget: só elementos com --wails-drop-target
  }, [])

  // Listener global para Command Center (Ctrl+K / Cmd+K)
  useEffect(() => {
    const handleGlobalKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setIsCommandCenterOpen((prev) => !prev)
      }
    }
    window.addEventListener('keydown', handleGlobalKeyDown)
    return () => window.removeEventListener('keydown', handleGlobalKeyDown)
  }, [])

  // Refs para capturar o estado mais atual no callback do WebSocket sem recriar listener
  const activeConvIdRef = useRef<string | null>(null)
  activeConvIdRef.current = activeConversationId
  const activeSessIdRef = useRef<string>('')
  activeSessIdRef.current = activeSessionId
  const streamingTextRef = useRef<string>('')
  streamingTextRef.current = streamingText
  const streamingThoughtRef = useRef<string>('')
  streamingThoughtRef.current = streamingThought
  const pendingStreamTextRef = useRef<string>('')
  const pendingStreamThoughtRef = useRef<string>('')
  const streamFlushRafRef = useRef<number | null>(null)
  const attachedFilesRef = useRef<string[]>([])
  attachedFilesRef.current = attachedFiles
  const isStreamingRef = useRef<boolean>(false)
  isStreamingRef.current = isStreaming
  const selectedCwdRef = useRef<string>('')
  selectedCwdRef.current = selectedCwd
  const selectedModelIdRef = useRef<string>('')
  selectedModelIdRef.current = selectedModelId
  const selectedModeIdRef = useRef<string>('')
  selectedModeIdRef.current = selectedModeId

  // Sincronizar tema no HTML e no localStorage
  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme)
    localStorage.setItem('gemini_theme', theme)
  }, [theme])

  const toggleTheme = () => {
    setTheme((prev) => (prev === 'dark' ? 'light' : 'dark'))
  }

  // Polling de status do navegador para verificar se há aprovações pendentes (modo ask)
  useEffect(() => {
    let active = true

    const checkStatus = async () => {
      const st = await fetchBrowserStatus()
      if (!active) return
      setBrowserApprovalsPending(st.approvalsPending || 0)
    }

    void checkStatus()
    const timer = setInterval(checkStatus, 15000)

    return () => {
      active = false
      clearInterval(timer)
    }
  }, [])

  // Quando approvalsPending > 0 ou lista não vazia: polling 2s
  useEffect(() => {
    let active = true

    if (browserApprovalsPending <= 0 && browserApprovals.length === 0) {
      return
    }

    const pollApprovals = async () => {
      const list = await fetchBrowserApprovals()
      if (!active) return
      setBrowserApprovals(list)
    }

    void pollApprovals()
    const timer = setInterval(pollApprovals, 2000)

    return () => {
      active = false
      clearInterval(timer)
    }
  }, [browserApprovalsPending, browserApprovals.length])

  const handleRespondBrowserApproval = useCallback(async (id: string, approve: boolean) => {
    setBrowserApprovals((prev) => prev.filter((item) => item.id !== id))
    await resolveBrowserApproval(id, approve)
  }, [])

  const handleInstallUpdate = useCallback(async () => {
    setIsInstallingUpdate(true)
    try {
      await installUpdate()
    } catch (err) {
      console.error('[updater] falha ao aplicar atualização:', err)
      setIsInstallingUpdate(false)
    }
  }, [])

  // Carrega o estado de autenticação do agente. Falhas de rede não bloqueiam a
  // UI (mantém o último estado conhecido).
  const loadAgentAuth = useCallback(async (): Promise<AgentAuthStatus | null> => {
    try {
      const status = await fetchAgentAuth()
      setAgentAuth(status)
      setAgentAuthError(status.error ?? null)
      return status
    } catch {
      return null
    }
  }, [])

  // O agente está deslogado quando a verificação foi concluída e não há credencial.
  const agentLocked = Boolean(agentAuth?.determined && !agentAuth.authenticated)

  // A licença bloqueia apenas quando a verificação foi concluída e não autoriza.
  const licenseLocked = Boolean(license?.determined && !license.licensed)

  const handleRefreshLicense = useCallback(async () => {
    setLicenseRefreshing(true)
    setLicenseError(null)
    try {
      const status = await refreshLicense()
      setLicense(status)
      if (status.determined && !status.licensed) {
        setLicenseError(status.error || null)
      }
    } catch (err: unknown) {
      setLicenseError(err instanceof Error ? err.message : 'Falha ao revalidar a licença')
    } finally {
      setLicenseRefreshing(false)
      // Recarrega o estado autoritativo logo após a tentativa.
      void fetchLicense().then(setLicense).catch(() => {})
    }
  }, [])

  // Inicia o fluxo OAuth e acompanha o resultado até autenticar ou falhar.
  const handleAgentLogin = useCallback(async () => {
    if (isLoggingIn) return
    setIsLoggingIn(true)
    setAgentAuthError(null)
    try {
      const res = await loginAgent()
      if (res.authenticated) {
        await loadAgentAuth()
        await handleRefreshLicense()
        void fetchAgentInfo().then(setAgentInfo).catch(() => {})
        return
      }
      // O usuário conclui o login no navegador; consulta o backend até refletir.
      for (let i = 0; i < 60; i++) {
        await new Promise((r) => setTimeout(r, 2000))
        const status = await loadAgentAuth()
        if (status?.authenticated) {
          setAgentAuthError(null)
          await handleRefreshLicense()
          void fetchAgentInfo().then(setAgentInfo).catch(() => {})
          return
        }
      }
      setAgentAuthError('O login não foi concluído. Tente novamente.')
    } catch (err: unknown) {
      setAgentAuthError(err instanceof Error ? err.message : 'Falha ao iniciar o login')
    } finally {
      setIsLoggingIn(false)
      await loadAgentAuth()
    }
  }, [isLoggingIn, loadAgentAuth, handleRefreshLicense])

  // Carregar dados iniciais do backend
  const loadInitialData = useCallback(async () => {
    // No Wails o token é injetado após o DOM ficar pronto; esperar evita que a
    // primeira leva de requisições saia sem autenticação (401 e UI vazia).
    await waitForSessionToken()

    // 1. Info da conta / agente e licença inicial
    const info = await fetchAgentInfo()
    setAgentInfo(info)
    await loadAgentAuth()
    try {
      const lic = await fetchLicense()
      setLicense(lic)
    } catch {
      // ignore
    }

    // 2. Modelos
    const modelList = await fetchModels()
    setModels(modelList)
    if (modelList.length > 0) {
      const def = modelList.find((m) => m.isDefault) || modelList[0]
      setSelectedModelId(def.id)
    }

    // 3. Workspaces
    const wsList = await fetchWorkspaces()
    setWorkspaces(wsList)
    if (wsList.length > 0) {
      setSelectedCwd(wsList[0].cwd)
    }

    // 4. Histórico de Conversas
    try {
      const convs = await fetchConversations()
      setConversations(convs)
    } catch {
      // ignore
    }

    // 5. Configurações se disponíveis via Wails binding
    if (window.go?.main?.App?.GetConfig) {
      try {
        const cfg = await window.go.main.App.GetConfig()
        setServerPort(cfg.port || 8399)
        setAgentCmd(cfg.agent || '')
      } catch {
        // ignore
      }
    }

    // 6. Verificar status de Onboarding (primeira execução)
    try {
      const done = await fetchOnboardingStatus()
      if (!done) {
        setIsOnboardingOpen(true)
      }
    } catch {
      // ignore
    }

    // 7. Verificar se há atualização pronta ou em andamento
    try {
      const upStatus = await fetchUpdaterStatus()
      if (upStatus) {
        setUpdateStatus(upStatus.status)
        if (upStatus.status === 'ready' && upStatus.update) {
          setAvailableUpdate(upStatus.update)
        }
      }
    } catch {
      // ignore
    }
  }, [])

  useEffect(() => {
    loadInitialData()
  }, [loadInitialData])

  // Mantém o estado de autenticação atualizado (ex.: logout feito fora do app).
  useEffect(() => {
    const id = window.setInterval(() => {
      void fetchAgentAuth()
        .then((status) => setAgentAuth(status))
        .catch(() => {})
    }, 15000)
    return () => window.clearInterval(id)
  }, [])

  // Iniciar e monitorar conexão WebSocket
  useEffect(() => {
    wsManager.connect()

    const unsubscribe = wsManager.subscribe((event: WSEvent) => {
      handleWSEvent(event)
    })

    return () => {
      unsubscribe()
    }
  }, [])

  // Processar eventos de WebSocket
  const handleWSEvent = useCallback((event: WSEvent) => {
    // 0. Eventos de push (atualizações e aprovações do navegador)
    if (event.type === 'update_available' && event.update) {
      setAvailableUpdate(event.update)
      setUpdateStatus('ready')
      return
    }

    if (event.type === 'update_status') {
      if (event.status) {
        setUpdateStatus(event.status)
        if (event.status === 'ready' && event.update) {
          setAvailableUpdate(event.update)
        }
      }
      return
    }

    if (event.type === 'license_status' && event.license) {
      setLicense(event.license)
      return
    }

    if (event.type === 'conversations_updated' || event.type === 'schedule_run_updated') {
      void fetchConversations().then(setConversations).catch(() => {})
      return
    }

    if (event.type === 'telegram_status') {
      return
    }

    if (event.type === 'browser_approval_requested') {
      void fetchBrowserApprovals().then((list) => {
        setBrowserApprovals(list)
        setBrowserApprovalsPending(list.length)
      })
      return
    }

    // 1. Atualizar Set de processamento para qualquer conversa
    const eventConvId = event.conversationId
    if (eventConvId) {
      if (event.type === 'turn_done' || event.type === 'error') {
        setProcessingConversationIds((prev) => {
          if (!prev.has(eventConvId)) return prev
          const next = new Set(prev)
          next.delete(eventConvId)
          return next
        })
      } else {
        setProcessingConversationIds((prev) => {
          if (prev.has(eventConvId)) return prev
          const next = new Set(prev)
          next.add(eventConvId)
          return next
        })
      }
    }

    // 2. Filtrar por conversa ou sessão se especificado para a UI ativa
    if (event.conversationId && event.conversationId !== activeConvIdRef.current) {
      return
    }
    if (event.sessionId && activeSessIdRef.current && event.sessionId !== activeSessIdRef.current) {
      return
    }

    switch (event.type) {
      case 'message_chunk':
        if (event.messageChunk?.text) {
          pendingStreamTextRef.current += event.messageChunk.text
          if (streamFlushRafRef.current === null) {
            streamFlushRafRef.current = requestAnimationFrame(() => {
              streamFlushRafRef.current = null
              const tDelta = pendingStreamTextRef.current
              const thDelta = pendingStreamThoughtRef.current
              pendingStreamTextRef.current = ''
              pendingStreamThoughtRef.current = ''
              if (tDelta) setStreamingText((prev) => prev + tDelta)
              if (thDelta) setStreamingThought((prev) => prev + thDelta)
            })
          }
        }
        break

      case 'thought_chunk':
        if (event.thoughtChunk?.text) {
          pendingStreamThoughtRef.current += event.thoughtChunk.text
          if (streamFlushRafRef.current === null) {
            streamFlushRafRef.current = requestAnimationFrame(() => {
              streamFlushRafRef.current = null
              const tDelta = pendingStreamTextRef.current
              const thDelta = pendingStreamThoughtRef.current
              pendingStreamTextRef.current = ''
              pendingStreamThoughtRef.current = ''
              if (tDelta) setStreamingText((prev) => prev + tDelta)
              if (thDelta) setStreamingThought((prev) => prev + thDelta)
            })
          }
        }
        break

      case 'tool_call':
        if (event.toolCall) {
          const tc = event.toolCall
          setActiveToolCalls((prev) => {
            const idx = prev.findIndex((item) => item.id === tc.id)
            if (idx >= 0) {
              const updated = [...prev]
              updated[idx] = tc
              return updated
            }
            return [...prev, tc]
          })
        }
        break

      case 'plan':
        if (event.plan) {
          setActivePlan(event.plan)
        }
        break

      case 'permission_request':
        if (event.permissionRequest) {
          setPendingPermission(event.permissionRequest)
        }
        break

      case 'turn_done':
      case 'error': {
        if (streamFlushRafRef.current !== null) {
          cancelAnimationFrame(streamFlushRafRef.current)
          streamFlushRafRef.current = null
        }
        const textToConsolidate = streamingTextRef.current + pendingStreamTextRef.current
        const thoughtToConsolidate = streamingThoughtRef.current + pendingStreamThoughtRef.current
        pendingStreamTextRef.current = ''
        pendingStreamThoughtRef.current = ''

        if (thoughtToConsolidate) {
          setMessages((prev) => [
            ...prev,
            {
              id: makeTempId(),
              conversationId: activeConvIdRef.current || '',
              seq: prev.length + 1,
              role: 'thought',
              content: thoughtToConsolidate,
              createdAt: Date.now()
            }
          ])
        }

        if (textToConsolidate) {
          setMessages((prev) => [
            ...prev,
            {
              id: makeTempId(),
              conversationId: activeConvIdRef.current || '',
              seq: prev.length + 1,
              role: 'assistant',
              content: textToConsolidate,
              createdAt: Date.now()
            }
          ])
        } else if (event.error?.msg) {
          setMessages((prev) => [
            ...prev,
            {
              id: makeTempId(),
              conversationId: activeConvIdRef.current || '',
              seq: prev.length + 1,
              role: 'error',
              content: event.error!.msg,
              createdAt: Date.now()
            }
          ])
        }

        // Limpar estados temporários do turno
        setStreamingText('')
        setStreamingThought('')
        setActiveToolCalls([])
        setPendingPermission(null)
        setActivePlan(null)
        setIsStreaming(false)

        // Atualizar lista e conversa do backend
        if (activeConvIdRef.current) {
          fetchConversation(activeConvIdRef.current).then((res) => {
            if (res.messages && res.messages.length > 0) {
              setMessages(res.messages)
            }
          }).catch(() => {})
          fetchConversations().then(setConversations).catch(() => {})
        }
        break
      }
    }
  }, [])

  // Manipular adição e remoção de arquivos anexados (máximo 10)
  const handleAddFiles = useCallback((newFiles: string[]) => {
    setAttachedFiles((prev) => {
      const combined = [...prev]
      for (const f of newFiles) {
        if (!combined.includes(f) && combined.length < 10) {
          combined.push(f)
        }
      }
      return combined
    })
  }, [])

  const handleRemoveFile = useCallback((index: number) => {
    setAttachedFiles((prev) => prev.filter((_, i) => i !== index))
  }, [])

  // Regenerar o último turno: trunca o histórico e reenvia o último prompt
  const handleRegenerate = useCallback(async () => {
    const convId = activeConvIdRef.current
    if (!convId || isStreamingRef.current) return
    if (agentLocked) {
      setAgentAuthError('Faça login para regenerar respostas do agente.')
      return
    }
    try {
      await regenerateConversation(convId)
      const res = await fetchConversation(convId)
      setMessages(res.messages || [])
      setIsStreaming(true)
      setStreamingText('')
      setStreamingThought('')
      setActiveToolCalls([])
      setPendingPermission(null)
      setActivePlan(null)
      setProcessingConversationIds((prev) => new Set(prev).add(convId))
    } catch {
      // Falha silenciosa: histórico permanece intacto
    }
  }, [agentLocked])

  // Editar o último prompt do usuário: trunca e reenvia com o novo texto
  const handleEditMessage = useCallback(async (newText: string) => {
    const convId = activeConvIdRef.current
    if (!convId || isStreamingRef.current || !newText.trim()) return
    if (agentLocked) {
      setAgentAuthError('Faça login para enviar mensagens ao agente.')
      return
    }
    try {
      await regenerateConversation(convId, newText.trim())
      const res = await fetchConversation(convId)
      setMessages(res.messages || [])
      setIsStreaming(true)
      setStreamingText('')
      setStreamingThought('')
      setActiveToolCalls([])
      setPendingPermission(null)
      setActivePlan(null)
      setProcessingConversationIds((prev) => new Set(prev).add(convId))
    } catch {
      // Falha silenciosa: histórico permanece intacto
    }
  }, [agentLocked])

  // Carregar capacidades de uma conversa (modes, tier, configOptions)
  const loadCapabilitiesForConv = useCallback(async (convId: string, fallbackModeId?: string) => {
    try {
      const caps = await fetchCapabilities(convId)
      if (caps.modes) {
        setActiveModes(caps.modes)
        const curr = fallbackModeId || caps.modes.currentModeId || caps.modes.current || ''
        if (curr) {
          setSelectedModeId(curr)
        }
      } else {
        setActiveModes(null)
      }
      if (caps.tier) {
        setAgentInfo((prev) => prev ? { ...prev, tier: caps.tier } : { email: null, tier: caps.tier })
      }
    } catch {
      setActiveModes(null)
    }
  }, [])

  // Selecionar conversa existente do histórico
  const handleSelectConversation = async (id: string) => {
    try {
      const data = await fetchConversation(id)
      setActiveConversationId(id)
      setActiveSessionId(data.conversation.sessionId || '')
      setMessages(data.messages || [])
      if (data.conversation.modelId) {
        setSelectedModelId(data.conversation.modelId)
      }
      if (data.conversation.modeId) {
        setSelectedModeId(data.conversation.modeId)
      }
      if (data.conversation.cwd) {
        setSelectedCwd(data.conversation.cwd)
      }
      // Estado de streaming coerente: se ESTA conversa está em turno, mantém a
      // visão ao vivo; se não, limpa resíduos da conversa anterior
      const processing = processingConversationIds.has(id)
      setIsStreaming(processing)
      if (!processing) {
        setStreamingText('')
        setStreamingThought('')
        setActiveToolCalls([])
        setPendingPermission(null)
        setActivePlan(null)
      }
      setAttachedFiles([])

      // Resumir conversa no ACP se necessário
      resumeConversation(id).then((res) => {
        if (res.sessionId) {
          setActiveSessionId(res.sessionId)
        }
      }).catch(() => {})

      // Buscar capabilities (modes, tier)
      loadCapabilitiesForConv(id, data.conversation.modeId)
    } catch {
      // ignore
    }
  }

  // Confirmar criação de nova conversa via Modal de Nova Conversa
  const handleConfirmNewConversation = async (cwd?: string) => {
    try {
      const newConv = await createConversation(cwd, selectedModelId, selectedModeId || undefined)
      setActiveConversationId(newConv.id)
      setActiveSessionId(newConv.sessionId)
      if (newConv.cwd) {
        setSelectedCwd(newConv.cwd)
      }
      setMessages([])
      setStreamingText('')
      setStreamingThought('')
      setActiveToolCalls([])
      setPendingPermission(null)
      setActivePlan(null)
      setIsStreaming(false)
      setDraftResetKey((k) => k + 1)
      setAttachedFiles([])
      fetchConversations().then(setConversations).catch(() => {})
      loadCapabilitiesForConv(newConv.id, newConv.modeId)
    } catch {
      // Se falhar, reseta para welcome view
      setActiveConversationId(null)
      setActiveSessionId('')
      setActiveModes(null)
      setMessages([])
    }
  }

  // Iniciar nova conversa (abre modal)
  const handleOpenNewConversationModal = () => {
    setIsNewConvModalOpen(true)
  }

  // Excluir conversa
  const handleDeleteConversation = async (id: string) => {
    try {
      await deleteConversation(id)
      setConversations((prev) => prev.filter((c) => c.id !== id))
      setProcessingConversationIds((prev) => {
        if (!prev.has(id)) return prev
        const next = new Set(prev)
        next.delete(id)
        return next
      })
      if (activeConversationId === id) {
        setActiveConversationId(null)
        setActiveSessionId('')
        setActiveModes(null)
        setSelectedModeId('')
        setMessages([])
        setDraftResetKey((k) => k + 1)
        setAttachedFiles([])
      }
    } catch {
      // ignore
    }
  }

  // Renomear conversa
  const handleRenameConversation = async (id: string, newTitle: string) => {
    const prevConvs = conversations
    setConversations((prev) =>
      prev.map((c) => (c.id === id ? { ...c, title: newTitle } : c))
    )
    try {
      await patchConversation(id, { title: newTitle })
      const updated = await fetchConversations()
      setConversations(updated)
    } catch (err) {
      setConversations(prevConvs)
      throw err
    }
  }

  // Alterar modelo
  const handleSelectModel = useCallback(async (modelId: string) => {
    setSelectedModelId(modelId)
    const convId = activeConvIdRef.current
    if (convId) {
      try {
        await patchConversation(convId, { modelId })
      } catch {
        // ignore
      }
    }
  }, [])

  // Alterar modo de operação
  const handleSelectMode = useCallback(async (modeId: string) => {
    setSelectedModeId(modeId)
    const convId = activeConvIdRef.current
    if (convId) {
      try {
        await setConversationMode(convId, modeId)
        setActiveModes((prev) => prev ? { ...prev, currentModeId: modeId, current: modeId } : null)
      } catch {
        // ignore
      }
    }
  }, [])

  // Enviar prompt
  const handleSendPrompt = useCallback(async (rawText: string) => {
    const text = rawText.trim()
    const filesToSend = [...attachedFilesRef.current]
    if (!text && filesToSend.length === 0) return
    if (isStreamingRef.current) return
    if (agentLocked) {
      setAgentAuthError('Faça login para enviar mensagens ao agente.')
      return
    }

    setAttachedFiles([])
    let convId = activeConvIdRef.current

    try {
      // Se não houver conversa ativa, cria uma nova
      if (!convId) {
        const newConv = await createConversation(selectedCwdRef.current || undefined, selectedModelIdRef.current, selectedModeIdRef.current || undefined)
        convId = newConv.id
        setActiveConversationId(newConv.id)
        setActiveSessionId(newConv.sessionId)
        if (newConv.cwd) {
          setSelectedCwd(newConv.cwd)
        }
        fetchConversations().then(setConversations).catch(() => {})
        loadCapabilitiesForConv(newConv.id, newConv.modeId)
      }

      // Adiciona convId ao conjunto de processamento
      setProcessingConversationIds((prev) => new Set(prev).add(convId!))

      // Prepara metadados dos arquivos anexados para exibição imediata
      const metaJSON = filesToSend.length > 0 ? JSON.stringify(filesToSend.map((f) => {
        const parts = f.split(/[/\\]/)
        const base = parts[parts.length - 1] || f
        return `${base} (${f})`
      })) : undefined

      // Adiciona mensagem do usuário na tela
      const userMsg: Message = {
        id: makeTempId(),
        conversationId: convId,
        seq: Date.now(),
        role: 'user',
        content: text || 'Arquivo(s) anexado(s)',
        meta: metaJSON,
        createdAt: Date.now()
      }
      setMessages((prev) => [...prev, userMsg])
      setIsStreaming(true)
      setStreamingText('')
      setStreamingThought('')
      setActiveToolCalls([])
      setPendingPermission(null)

      // Envia prompt ao backend com lista de arquivos
      await sendPrompt(convId, text, filesToSend)
    } catch (err: unknown) {
      setIsStreaming(false)
      if (err instanceof AgentNotAuthenticatedError) {
        // O estado local estava defasado: reflete o deslogue na UI.
        await loadAgentAuth()
      }
      if (convId) {
        setProcessingConversationIds((prev) => {
          if (!prev.has(convId!)) return prev
          const next = new Set(prev)
          next.delete(convId!)
          return next
        })
      }
      const errorMsg = err instanceof Error ? err.message : 'Erro ao processar mensagem'
      setMessages((prev) => [
        ...prev,
        {
          id: makeTempId(),
          conversationId: convId || '',
          seq: prev.length + 1,
          role: 'error',
          content: errorMsg,
          createdAt: Date.now()
        }
      ])
    }
  }, [agentLocked, loadAgentAuth, loadCapabilitiesForConv])

  // Cancelar turno
  const handleCancelTurn = useCallback(async () => {
    try {
      await cancelTurn(activeSessIdRef.current)
      setIsStreaming(false)
      const convId = activeConvIdRef.current
      if (convId) {
        setProcessingConversationIds((prev) => {
          if (!prev.has(convId)) return prev
          const next = new Set(prev)
          next.delete(convId)
          return next
        })
      }
    } catch {
      // ignore
    }
  }, [])

  // Responder pedido de permissão
  const handleRespondPermission = useCallback(async (callId: string, allow: boolean) => {
    try {
      await respondPermission(callId, allow)
      setPendingPermission(null)
    } catch {
      // ignore
    }
  }, [])

  // Negar pedido de permissão e responder com feedback em texto
  const handleRejectWithFeedback = async (callId: string, feedback: string) => {
    try {
      await respondPermission(callId, false)
      setPendingPermission(null)
      if (activeConversationId && feedback.trim()) {
        await sendPrompt(activeConversationId, feedback.trim())
      }
    } catch {
      // ignore
    }
  }

  const handleOpenSettings = (tab?: SettingsTab) => {
    setSettingsTab(tab || 'general')
    setIsSettingsOpen(true)
  }

  useEffect(() => {
    const onOpenBrowser = () => {
      handleOpenSettings('browser')
    }
    window.addEventListener('open-browser-settings', onOpenBrowser)
    return () => {
      window.removeEventListener('open-browser-settings', onOpenBrowser)
    }
  }, [])

  const isWelcome = !activeConversationId && messages.length === 0
  const activeConversation = conversations.find((c) => c.id === activeConversationId)
  const currentCwd = activeConversation?.cwd || selectedCwd || ''

  // Sem licença válida, o app só mostra a tela de bloqueio.
  if (licenseLocked) {
    return (
      <LicenseGate
        license={license}
        onRefresh={handleRefreshLicense}
        refreshing={licenseRefreshing}
        onLogin={handleAgentLogin}
        loginPending={isLoggingIn}
        error={licenseError}
      />
    )
  }

  return (
    <div
      style={{
        display: 'flex',
        width: '100vw',
        height: '100vh',
        backgroundColor: 'var(--bg-app)',
        color: 'var(--text-primary)',
        overflow: 'hidden'
      }}
    >
      {/* Sidebar esquerda (280px, colapsável) */}
      <Sidebar
        conversations={conversations}
        activeConversationId={activeConversationId}
        processingConversationIds={processingConversationIds}
        workspaces={workspaces}
        selectedCwd={selectedCwd}
        agentInfo={agentInfo}
        agentAuth={agentAuth}
        onLogin={handleAgentLogin}
        loginPending={isLoggingIn}
        theme={theme}
        onToggleTheme={toggleTheme}
        onNewConversation={handleOpenNewConversationModal}
        onSelectConversation={handleSelectConversation}
        onDeleteConversation={handleDeleteConversation}
        onRenameConversation={handleRenameConversation}
        onSelectCwd={(cwd) => setSelectedCwd(cwd)}
        onOpenSettings={(tab) => handleOpenSettings(tab || 'general')}
        onOpenBrowserSettings={() => handleOpenSettings('browser')}
      />

      {/* Área Central: Welcome State ou Chat View */}
      <main style={{ flex: 1, height: '100vh', display: 'flex', flexDirection: 'column', position: 'relative' }}>
        {isWelcome ? (
          <WelcomeView
            draftResetKey={draftResetKey}
            onSend={handleSendPrompt}
            onCancel={handleCancelTurn}
            isStreaming={isStreaming}
            models={models}
            selectedModelId={selectedModelId}
            onSelectModel={handleSelectModel}
            modes={activeModes}
            selectedModeId={selectedModeId}
            onSelectMode={handleSelectMode}
            files={attachedFiles}
            onAddFiles={handleAddFiles}
            onRemoveFile={handleRemoveFile}
            cwd={currentCwd}
            locked={agentLocked || licenseLocked}
            onLogin={handleAgentLogin}
            loginPending={isLoggingIn}
            authError={agentAuthError}
          />
        ) : (
          <ChatView
            messages={messages}
            streamingText={streamingText}
            streamingThought={streamingThought}
            activeToolCalls={activeToolCalls}
            pendingPermission={pendingPermission}
            activePlan={activePlan}
            isStreaming={isStreaming}
            draftResetKey={draftResetKey}
            onSend={handleSendPrompt}
            onCancel={handleCancelTurn}
            onRespondPermission={handleRespondPermission}
            models={models}
            selectedModelId={selectedModelId}
            onSelectModel={handleSelectModel}
            modes={activeModes}
            selectedModeId={selectedModeId}
            onSelectMode={handleSelectMode}
            files={attachedFiles}
            onAddFiles={handleAddFiles}
            onRemoveFile={handleRemoveFile}
            cwd={currentCwd}
            onRegenerate={handleRegenerate}
            onEditMessage={handleEditMessage}
            conversationTitle={activeConversation?.title || ''}
            conversationId={activeConversationId || undefined}
            locked={agentLocked || licenseLocked}
            onLogin={handleAgentLogin}
            loginPending={isLoggingIn}
            authError={agentAuthError}
          />
        )}
      </main>

      {/* Modal de Nova Conversa (Workspace Selection / Temporária) */}
      <NewConversationModal
        isOpen={isNewConvModalOpen}
        onClose={() => setIsNewConvModalOpen(false)}
        workspaces={workspaces}
        onStartConversation={handleConfirmNewConversation}
      />

      {/* Modal de Configurações */}
      <SettingsModal
        isOpen={isSettingsOpen}
        onClose={() => setIsSettingsOpen(false)}
        port={serverPort}
        agentCmd={agentCmd}
        theme={theme}
        onToggleTheme={toggleTheme}
        initialTab={settingsTab}
        cwd={currentCwd}
        onSelectConversation={handleSelectConversation}
      />

      {/* Modal Central Rico de Permissão */}
      <PermissionDialog
        request={pendingPermission}
        onRespond={handleRespondPermission}
        onRejectWithFeedback={handleRejectWithFeedback}
        disabled={!isStreaming}
      />

      {/* Modal de Aprovação de Ação do Navegador (Modo Ask) */}
      <BrowserApprovalModal
        approval={browserApprovals[0] || null}
        onRespond={handleRespondBrowserApproval}
      />

      {/* Command Center Ctrl+K */}
      <CommandCenterModal
        isOpen={isCommandCenterOpen}
        onClose={() => setIsCommandCenterOpen(false)}
        onNewConversation={handleOpenNewConversationModal}
        onToggleTheme={toggleTheme}
        onOpenSettings={handleOpenSettings}
        onSelectConversation={handleSelectConversation}
        theme={theme}
      />

      {/* Onboarding Wizard de Primeira Execução */}
      <OnboardingModal
        isOpen={isOnboardingOpen}
        onClose={() => setIsOnboardingOpen(false)}
      />

      {/* Banner de Atualização Disponível */}
      <UpdateBanner
        update={availableUpdate}
        status={updateStatus}
        onInstall={handleInstallUpdate}
        onDismiss={() => {
          setAvailableUpdate(null)
          setUpdateStatus('idle')
        }}
        isInstalling={isInstallingUpdate}
      />
    </div>
  )
}
