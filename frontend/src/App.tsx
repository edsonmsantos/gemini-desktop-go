import React, { useState, useEffect, useCallback, useRef } from 'react'
import { Sidebar } from './components/Sidebar'
import { WelcomeView } from './components/WelcomeView'
import { ChatView } from './components/ChatView'
import { SettingsModal } from './components/SettingsModal'
import { NewConversationModal } from './components/NewConversationModal'
import { PermissionDialog } from './components/PermissionDialog'
import { UserQuestionDialog } from './components/UserQuestionDialog'
import { ConversationHeader } from './components/ConversationHeader'
import { RightInspectorPanel } from './components/RightInspectorPanel'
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
  activateLicense,
  loginAgent,
  AgentNotAuthenticatedError,
  waitForSessionToken,
  fetchOnboardingStatus,
  fetchModels,
  fetchEngines,
  selectEngine,
  fetchWorkspaces,
  fetchConversations,
  fetchConversation,
  fetchConversationState,
  fetchCapabilities,
  setConversationMode,
  setConversationPlanMode,
  compactConversation,
  createConversation,
  patchConversation,
  deleteConversation,
  sendPrompt,
  resumeConversation,
  regenerateConversation,
  respondPermission,
  respondUserQuestion,
  cancelTurn,
  fetchBrowserStatus,
  fetchBrowserApprovals,
  resolveBrowserApproval,
  installUpdate,
  fetchUpdaterStatus,
  checkUpdateOnFocus,
  wsManager
} from './api'
import {
  AgentInfo,
  AgentAuthStatus,
  BrowserApproval,
  ContextUsage,
  Conversation,
  Message,
  Model,
  ModesInfo,
  PermissionRequest,
  Plan,
  LicenseStatus,
  SettingsTab,
  SubagentUpdate,
  ToolCall,
  UpdateInfo,
  UserQuestionAnswer,
  UserQuestionRequest,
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
  const [isNativeEngine, setIsNativeEngine] = useState<boolean>(false)
  const [activeEngineId, setActiveEngineId] = useState<string>('acp:agy')
  const [activeEngineLabel, setActiveEngineLabel] = useState<string>('')
  const [uiMode, setUIMode] = useState<'simple' | 'complete'>('simple')
  const [reasoningEffort, setReasoningEffort] = useState<string>('high')
  const [inspectorOpen, setInspectorOpen] = useState<boolean>(true)
  const [changedFilesCount, setChangedFilesCount] = useState<number>(0)
  const [planActive, setPlanActive] = useState<boolean>(false)
  const [contextUsage, setContextUsage] = useState<ContextUsage | null>(null)
  const [pendingUserQuestion, setPendingUserQuestion] = useState<UserQuestionRequest | null>(null)
  const [activeSubagents, setActiveSubagents] = useState<SubagentUpdate[]>([])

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
  const [updateStatus, setUpdateStatus] = useState<'idle' | 'checking' | 'downloading' | 'ready' | 'error' | 'scheduled'>('idle')
  const [isInstallingUpdate, setIsInstallingUpdate] = useState<boolean>(false)
  // Atualização agendada para ser aplicada ao encerrar o app ("Instalar ao sair").
  const [updateScheduled, setUpdateScheduled] = useState<boolean>(false)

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
  // Timestamp da última checagem de atualização disparada ao focar a janela.
  const lastUpdateFocusCheckRef = useRef<number>(0)
  // Versão atualmente exibida no banner (permite distinguir uma versão nova de
  // uma reemissão do mesmo `update_available` após uma checagem em background).
  const availableUpdateRef = useRef<UpdateInfo | null>(null)
  availableUpdateRef.current = availableUpdate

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
  // Esse bloqueio só faz sentido para motores que usam o agente ACP: o motor
  // nativo (chave própria) e o modo Tokens Stivetec autenticam por outros meios.
  // Bloquear a UI nesses casos impedia o uso de um motor que não depende do login.
  const acpLoginRequired = Boolean(agentAuth?.determined && !agentAuth.authenticated) && !isNativeEngine
  const agentLocked = acpLoginRequired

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

  const handleActivateLicense = useCallback(async (email: string, activationCode: string) => {
    setLicenseError(null)
    try {
      const status = await activateLicense(email, activationCode)
      setLicense(status)
      if (status.determined && !status.licensed) {
        setLicenseError(status.error || null)
      }
    } catch (err: unknown) {
      setLicenseError(err instanceof Error ? err.message : 'Falha ao ativar a licença')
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

    // 2. Modelos e Motor ativo
    try {
      const eng = await fetchEngines()
      setIsNativeEngine(eng.engineType === 'native')
      setActiveEngineId(eng.activeEngineId || 'acp:agy')
      setUIMode(eng.uiMode === 'complete' ? 'complete' : 'simple')
      setReasoningEffort(eng.reasoningEffort || 'high')
      const matched = eng.engines?.find((e) => e.id === eng.activeEngineId)
      setActiveEngineLabel(matched?.label || '')
    } catch {
      // ignore
    }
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
        if (upStatus.status === 'scheduled') {
          setUpdateScheduled(true)
        }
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

    // Após reconectar, eventos podem ter sido perdidos (turn_done, chunks).
    // Reconcilia o indicador de trabalho com o estado real do backend para não
    // ficar "processando" eternamente nem parar de indicar um turno em curso.
    const offReconnect = wsManager.onReconnect(() => {
      const convId = activeConvIdRef.current
      if (!convId) return
      void fetchConversationState(convId).then((st) => {
        setIsStreaming(Boolean(st.running))
        setProcessingConversationIds((prev) => {
          const has = prev.has(convId)
          if (st.running === has) return prev
          const next = new Set(prev)
          if (st.running) next.add(convId)
          else next.delete(convId)
          return next
        })
        if (st.tokenUsage) setContextUsage(st.tokenUsage)
        fetchConversation(convId).then((res) => {
          if (res.messages && res.messages.length > 0) setMessages(res.messages)
        }).catch(() => {})
      }).catch(() => {})
    })

    return () => {
      unsubscribe()
      offReconnect()
    }
  }, [])

  // Checagem de atualização ao focar/restaurar a janela. O debounce de ~60s evita
  // uma consulta a cada alt-tab; o backend ainda aplica o throttle de 10 min.
  useEffect(() => {
    const handleWindowFocus = () => {
      const now = Date.now()
      if (now - lastUpdateFocusCheckRef.current < 60_000) return
      lastUpdateFocusCheckRef.current = now
      void checkUpdateOnFocus()
    }
    window.addEventListener('focus', handleWindowFocus)
    return () => window.removeEventListener('focus', handleWindowFocus)
  }, [])

  // Re-sincroniza o estado de motor/modelos após uma troca de motor. Usado quando
  // o usuário troca o motor nas Configurações e quando o próprio backend muda o
  // motor ativo por conta própria (evento WS `engines_updated`, ex.: licença nova
  // que passa a usar os Tokens Stivetec).
  const refreshEngineState = useCallback(async () => {
    // Dependências do motor (login do agente, conta e licença) são recarregadas
    // em paralelo, como antes.
    void loadAgentAuth()
    void fetchAgentInfo().then(setAgentInfo).catch(() => {})
    void fetchLicense().then(setLicense).catch(() => {})

    const [eng, list] = await Promise.all([
      fetchEngines().catch(() => null),
      fetchModels().catch(() => null)
    ])
    if (eng) {
      setIsNativeEngine(eng.engineType === 'native')
      setActiveEngineId(eng.activeEngineId || 'acp:agy')
      setUIMode(eng.uiMode === 'complete' ? 'complete' : 'simple')
      setReasoningEffort(eng.reasoningEffort || 'high')
      const matched = eng.engines?.find((e) => e.id === eng.activeEngineId)
      setActiveEngineLabel(matched?.label || '')
    }
    if (list) {
      setModels(list)
      if (list.length > 0) {
        const def = list.find((m) => m.isDefault) || list[0]
        setSelectedModelId(def.id)
      }
    }
  }, [loadAgentAuth])

  // Processar eventos de WebSocket
  const handleWSEvent = useCallback((event: WSEvent) => {
    // 0. Eventos de push (atualizações e aprovações do navegador)
    if (event.type === 'update_available' && event.update) {
      const isNewVersion = availableUpdateRef.current?.version !== event.update.version
      setAvailableUpdate(event.update)
      setUpdateStatus('ready')
      // Uma versão nova apareceu: o agendamento anterior deixa de valer. Uma
      // reemissão da mesma versão (checagem em background) preserva o agendamento.
      if (isNewVersion) setUpdateScheduled(false)
      return
    }

    if (event.type === 'update_status') {
      if (event.status) {
        setUpdateStatus(event.status)
        if (event.status === 'scheduled') {
          setUpdateScheduled(true)
        }
        if (event.status === 'ready' && event.update) {
          if (availableUpdateRef.current?.version !== event.update.version) {
            setUpdateScheduled(false)
          }
          setAvailableUpdate(event.update)
        }
      }
      return
    }

    if (event.type === 'license_status' && event.license) {
      setLicense(event.license)
      return
    }

    if (event.type === 'models_updated' && Array.isArray(event.models)) {
      setModels(event.models)
      if (event.models.length > 0) {
        const def = event.models.find((m) => m.isDefault) || event.models[0]
        setSelectedModelId(def.id)
      }
      return
    }

    // O backend pode trocar o motor ativo por conta própria (ex.: licença nova
    // com Tokens Stivetec). Re-sincroniza motor, modelos, conta e licença.
    if (event.type === 'engines_updated') {
      void refreshEngineState()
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
      if (event.type === 'turn_done') {
        // Há prompt enfileirado: o próximo turno começa em seguida, então a
        // conversa continua "processando" para não piscar/encerrar o loading.
        if (!event.turnDone?.queuePending) {
          setProcessingConversationIds((prev) => {
            if (!prev.has(eventConvId)) return prev
            const next = new Set(prev)
            next.delete(eventConvId)
            return next
          })
        }
      } else if (event.type === 'error') {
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
    // O sessionId pode mudar ao trocar de motor (ex.: ACP → nativo cria
    // "native-<convId>"). Se a conversa é a ativa, os eventos valem sempre;
    // filtrar por sessão aqui descartaria justamente o turno novo e a UI
    // ficaria "muda" enquanto o erro só aparecia em notificação do SO.
    if (
      !event.conversationId &&
      event.sessionId &&
      activeSessIdRef.current &&
      event.sessionId !== activeSessIdRef.current
    ) {
      return
    }

    switch (event.type) {
      case 'message_chunk':
        if (event.messageChunk?.text) {
          if (!isStreamingRef.current) setIsStreaming(true)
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
          if (!isStreamingRef.current) setIsStreaming(true)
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
          if (!isStreamingRef.current) setIsStreaming(true)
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

      case 'context_usage':
        if (event.contextUsage) {
          setContextUsage(event.contextUsage)
        }
        break

      case 'user_question':
        if (event.userQuestion) {
          setPendingUserQuestion(event.userQuestion)
        }
        break

      case 'plan_mode_updated':
        if (event.planMode) {
          setPlanActive(Boolean(event.planMode.active))
        }
        break

      case 'subagent_update':
        if (event.subagent) {
          const sub = event.subagent
          setActiveSubagents((prev) => {
            const idx = prev.findIndex((s) => s.id === sub.id)
            if (idx >= 0) {
              const next = [...prev]
              next[idx] = sub
              return next
            }
            return [...prev, sub]
          })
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
        setPendingUserQuestion(null)
        setActiveSubagents([])
        setActivePlan(null)

        // Fila de steering: o próximo turno começa imediatamente. Mantém o
        // indicador de trabalho ativo e não descarta o estado até ele começar,
        // senão a UI fica muda justamente na virada entre turnos.
        const queuePending = Boolean(event.turnDone?.queuePending)
        if (!queuePending) {
          setIsStreaming(false)
        }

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
  }, [refreshEngineState])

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
      setPendingUserQuestion(null)
      setActiveSubagents([])
      setPlanActive(false)
      setContextUsage(null)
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
      setPendingUserQuestion(null)
      setActiveSubagents([])
      setPlanActive(false)
      setContextUsage(null)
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
      if (typeof caps.planActive === 'boolean') {
        setPlanActive(caps.planActive)
      }
      if (caps.tokenUsage !== undefined) {
        setContextUsage(caps.tokenUsage ?? null)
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
        setPendingUserQuestion(null)
        setActiveSubagents([])
        setActivePlan(null)
      }
      setAttachedFiles([])

      void fetchConversationState(id).then((st) => {
        setPlanActive(Boolean(st.planActive))
        setContextUsage(st.tokenUsage ?? null)
        if (!processing && st.todos && st.todos.length > 0) {
          setActivePlan({ entries: st.todos })
        }
        // Reconcilia o indicador com a verdade do backend: cobre evento perdido
        // durante reconexão do WebSocket e turnos encadeados (steering).
        if (st.running && !processing) {
          setIsStreaming(true)
          setProcessingConversationIds((prev) => new Set(prev).add(id))
        } else if (!st.running && processing) {
          setProcessingConversationIds((prev) => {
            if (!prev.has(id)) return prev
            const next = new Set(prev)
            next.delete(id)
            return next
          })
          setIsStreaming(false)
        }
      }).catch(() => {})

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
      setPendingUserQuestion(null)
      setActiveSubagents([])
      setPlanActive(false)
      setContextUsage(null)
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
        setPlanActive(false)
        setContextUsage(null)
        setActiveSubagents([])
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
    const convId = activeConvIdRef.current
    const previous = selectedModelIdRef.current
    setSelectedModelId(modelId)
    if (convId) {
      try {
        await patchConversation(convId, { modelId })
      } catch (err) {
        // O backend recusa modelo incompatível com o motor ativo: reverte a UI
        // para não exibir um modelo que não seria realmente usado no próximo turno.
        setSelectedModelId(previous)
        const msg = err instanceof Error ? err.message : 'Modelo incompatível com o motor ativo'
        setAgentAuthError(msg)
        return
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
    if (agentLocked) {
      setAgentAuthError('Faça login para enviar mensagens ao agente.')
      return
    }

    setAttachedFiles([])
    let convId = activeConvIdRef.current

    // A criação da conversa pode levar segundos (o agente inicializa os MCPs no
    // session/new). Por isso a UI muda IMEDIATAMENTE — mensagem do usuário e
    // estado de "processando" — e só depois a conversa é criada/envio é feito.
    const streaming = isStreamingRef.current

    // Metadados dos arquivos anexados para exibição imediata
    const metaJSON = filesToSend.length > 0 ? JSON.stringify(filesToSend.map((f) => {
      const parts = f.split(/[/\\]/)
      const base = parts[parts.length - 1] || f
      return `${base} (${f})`
    })) : undefined

    // Mensagem do usuário aparece na hora
    const userMsg: Message = {
      id: makeTempId(),
      conversationId: convId || '',
      seq: Date.now(),
      role: 'user',
      content: text || 'Arquivo(s) anexado(s)',
      meta: metaJSON,
      createdAt: Date.now()
    }
    setMessages((prev) => [...prev, userMsg])

    // Indicador de "trabalhando" aparece na hora, antes de qualquer rede
    if (!streaming) {
      setIsStreaming(true)
      setStreamingText('')
      setStreamingThought('')
      setActiveToolCalls([])
      setPendingPermission(null)
    }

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
        // Ajusta o conversationId da mensagem otimista já exibida.
        const newId = newConv.id
        setMessages((prev) =>
          prev.map((m) => (m.id === userMsg.id ? { ...m, conversationId: newId } : m))
        )
        fetchConversations().then(setConversations).catch(() => {})
        loadCapabilitiesForConv(newConv.id, newConv.modeId)
      }

      // Durante um turno ativo, o prompt é enfileirado (steering) e roda em seguida.
      if (!streaming) {
        setProcessingConversationIds((prev) => new Set(prev).add(convId!))
      }

      // Envia prompt ao backend com lista de arquivos
      await sendPrompt(convId, text, filesToSend)
    } catch (err: unknown) {
      // Remove a mensagem otimista que não chegou a ser enviada e mostra o erro.
      setMessages((prev) => prev.filter((m) => m.id !== userMsg.id))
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

  const handleSubmitUserQuestion = useCallback(async (callId: string, answers: UserQuestionAnswer[], skipped: boolean) => {
    try {
      await respondUserQuestion(callId, answers, skipped)
    } finally {
      setPendingUserQuestion(null)
    }
  }, [])

  const handleTogglePlanMode = useCallback(async () => {
    const next = !planActive
    let convId = activeConvIdRef.current
    if (!convId) {
      try {
        const newConv = await createConversation(selectedCwdRef.current || undefined, selectedModelIdRef.current, selectedModeIdRef.current || undefined)
        convId = newConv.id
        setActiveConversationId(newConv.id)
        setActiveSessionId(newConv.sessionId)
        fetchConversations().then(setConversations).catch(() => {})
      } catch {
        return
      }
    }
    setPlanActive(next)
    try {
      await setConversationPlanMode(convId, next)
    } catch {
      setPlanActive(!next)
    }
  }, [planActive])

  const handleCompactConversation = useCallback(async () => {
    const convId = activeConvIdRef.current
    if (!convId || isStreamingRef.current) return
    const res = await compactConversation(convId)
    if (res.tokenUsage) {
      setContextUsage(res.tokenUsage)
    }
  }, [])

  const handleToggleUIMode = useCallback(async () => {
    const nextMode: 'simple' | 'complete' = uiMode === 'complete' ? 'simple' : 'complete'
    setUIMode(nextMode)
    if (nextMode === 'complete') {
      setInspectorOpen(true)
    }
    try {
      await selectEngine({ engineId: activeEngineId, uiMode: nextMode })
    } catch {
      // mantém estado local se falhar
    }
  }, [uiMode, activeEngineId])

  const handleSelectReasoningEffort = useCallback(async (effort: string) => {
    setReasoningEffort(effort)
    try {
      await selectEngine({ engineId: activeEngineId, reasoningEffort: effort })
    } catch {
      // ignore
    }
  }, [activeEngineId])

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
        onActivate={handleActivateLicense}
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

      {/* Área Central + Cabeçalho & Inspetor (Modo Completo DeepSeek) */}
      <div style={{ flex: 1, height: '100vh', display: 'flex', flexDirection: 'column', minWidth: 0 }}>
        {uiMode === 'complete' && (
          <ConversationHeader
            title={activeConversation?.title}
            cwd={currentCwd}
            engineLabel={activeEngineLabel}
            modelId={selectedModelId}
            isNativeEngine={isNativeEngine}
            planActive={planActive}
            onTogglePlanMode={handleTogglePlanMode}
            uiMode={uiMode}
            onToggleUIMode={() => void handleToggleUIMode()}
            inspectorOpen={inspectorOpen}
            onToggleInspector={() => setInspectorOpen((p) => !p)}
            runningSubagentsCount={activeSubagents.filter((s) => s.status === 'running').length}
            changedFilesCount={changedFilesCount}
            onOpenSettings={() => handleOpenSettings('general')}
          />
        )}

        <div style={{ flex: 1, display: 'flex', minHeight: 0, overflow: 'hidden' }}>
          <main style={{ flex: 1, height: '100%', display: 'flex', flexDirection: 'column', position: 'relative', minWidth: 0 }}>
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
                isNativeEngine={isNativeEngine}
                planActive={planActive}
                onTogglePlanMode={handleTogglePlanMode}
                contextUsage={contextUsage}
                onCompact={handleCompactConversation}
                uiMode={uiMode}
                reasoningEffort={reasoningEffort}
                onSelectReasoningEffort={(e) => void handleSelectReasoningEffort(e)}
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
                isNativeEngine={isNativeEngine}
                planActive={planActive}
                onTogglePlanMode={handleTogglePlanMode}
                contextUsage={contextUsage}
                onCompact={handleCompactConversation}
                activeSubagents={activeSubagents}
                uiMode={uiMode}
                onToggleUIMode={() => void handleToggleUIMode()}
                reasoningEffort={reasoningEffort}
                onSelectReasoningEffort={(e) => void handleSelectReasoningEffort(e)}
              />
            )}
          </main>

          {uiMode === 'complete' && (
            <RightInspectorPanel
              isOpen={inspectorOpen}
              onClose={() => setInspectorOpen(false)}
              conversationId={activeConversationId || undefined}
              cwd={currentCwd}
              isStreaming={isStreaming}
              isNativeEngine={isNativeEngine}
              planActive={planActive}
              onTogglePlanMode={handleTogglePlanMode}
              activePlan={activePlan}
              activeToolCalls={activeToolCalls}
              activeSubagents={activeSubagents}
              contextUsage={contextUsage}
              onCompact={handleCompactConversation}
              onChangedCountChange={setChangedFilesCount}
              onCancelTurn={() => void handleCancelTurn()}
            />
          )}
        </div>
      </div>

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
        onEngineChanged={() => {
          void refreshEngineState()
        }}
      />

      {/* Modal Central Rico de Permissão */}
      <PermissionDialog
        request={pendingPermission}
        onRespond={handleRespondPermission}
        onRejectWithFeedback={handleRejectWithFeedback}
        disabled={!isStreaming}
      />

      {/* Modal Interativo de Perguntas ao Usuário / Revisão de Plano */}
      <UserQuestionDialog
        request={pendingUserQuestion}
        cwd={currentCwd}
        onSubmit={handleSubmitUserQuestion}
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
        isStreaming={isStreaming}
        updateScheduled={updateScheduled}
        onScheduledChange={setUpdateScheduled}
      />
    </div>
  )
}
