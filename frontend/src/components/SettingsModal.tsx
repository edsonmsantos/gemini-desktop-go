import React, { useState, useEffect, useCallback } from 'react'
import {
  ChevronRightIcon,
  CloseIcon,
  ClockIcon,
  GlobeIcon,
  PenIcon,
  RefreshIcon,
  SendIcon,
  SettingsIcon,
  SpinnerIcon,
  TerminalIcon,
  ToolIcon,
  ZapIcon
} from './icons'
import './SettingsFullScreen.css'
import { ChangedFile, CustomProvider, DiagnosticsInfo, EnginesState, MCPServer, SavedPrompt, SettingsTab, Skill, SkillGroupInfo, SkillPackState, WorkspaceInstructionFile } from '../types'
import {
  fetchMCPServers,
  fetchSkills,
  syncSkillPacks,
  toggleSkillPack,
  saveSkillVaultSecret,
  deleteSkillVaultSecret,
  toggleMCPServer,
  fetchSavedPrompts,
  createSavedPrompt,
  updateSavedPrompt,
  deleteSavedPrompt,
  getRuntimeConfig,
  updateRuntimeConfig,
  fetchEngines,
  fetchStivetecStatus,
  syncStivetecCredential,
  selectEngine,
  type StivetecStatus,
  saveCustomProvider,
  deleteCustomProvider,
  getWorkspaceInstructionFile,
  saveWorkspaceInstructionFile,
  fetchDiagnostics,
  checkUpdaterNow,
  revealLogsFolder,
  fetchChangedFiles,
  fetchFileDiff,
  openInEditor,
  exportConversationsBulk
} from '../api'
import { BrowserSetupWizard } from './BrowserSetupWizard'
import { DiffViewer } from './DiffViewer'
import { SchedulesTab } from './SchedulesTab'
import { TelegramBotTab } from './TelegramBotTab'

// Cor do rótulo de status do git (M=modificado, A=adicionado, D=removido, ?=novo).
function statusColor(status: string): string {
  const s = (status || '').trim()
  if (s.includes('?')) return 'var(--status-completed)'
  if (s.includes('A')) return 'var(--status-completed)'
  if (s.includes('D')) return 'var(--status-failed)'
  if (s.includes('R') || s.includes('C')) return 'var(--accent-blue)'
  return 'var(--status-progress)'
}

// Estilo compartilhado dos inputs do formulário de provedor.
const providerInputStyle: React.CSSProperties = {
  padding: '8px 10px',
  borderRadius: 6,
  border: '1px solid var(--border-subtle)',
  backgroundColor: 'var(--bg-app)',
  color: 'var(--text-primary)',
  fontSize: 13
}

interface SettingsModalProps {
  isOpen: boolean
  onClose: () => void
  port: number
  agentCmd: string
  theme: 'dark' | 'light'
  onToggleTheme: () => void
  initialTab?: SettingsTab
  cwd?: string
  onSelectConversation?: (id: string) => void
  onEngineChanged?: () => void
}

export const SettingsModal: React.FC<SettingsModalProps> = ({
  isOpen,
  onClose,
  port,
  agentCmd,
  theme,
  onToggleTheme,
  initialTab = 'general',
  cwd,
  onSelectConversation,
  onEngineChanged
}) => {
  const [activeTab, setActiveTab] = useState<SettingsTab>(initialTab)

  useEffect(() => {
    if (isOpen) {
      setActiveTab(initialTab)
    }
  }, [isOpen, initialTab])

  useEffect(() => {
    if (!isOpen) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        onClose()
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [isOpen, onClose])

  // Estado do Modo Desenvolvedor
  const [isDeveloperMode, setIsDeveloperMode] = useState<boolean>(false)
  // MCPs dinâmicos no motor nativo (índice + ativação sob demanda).
  const [dynamicMCP, setDynamicMCP] = useState<boolean>(true)
  const [savingDynamicMCP, setSavingDynamicMCP] = useState<boolean>(false)
  // Diagnóstico anônimo (heartbeat + erros anonimizados).
  const [telemetryEnabled, setTelemetryEnabled] = useState<boolean>(true)
  const [savingTelemetry, setSavingTelemetry] = useState<boolean>(false)
  const [updateChannel, setUpdateChannel] = useState<string>('stable')
  const [isSavingDevConfig, setIsSavingDevConfig] = useState<boolean>(false)
  // Verificação automática de atualizações em segundo plano (periódica + ao focar).
  const [autoUpdateCheck, setAutoUpdateCheck] = useState<boolean>(true)
  const [savingAutoUpdateCheck, setSavingAutoUpdateCheck] = useState<boolean>(false)
  const [checkingUpdate, setCheckingUpdate] = useState<boolean>(false)
  const [updateFeedback, setUpdateFeedback] = useState<string | null>(null)
  const [revealingLogs, setRevealingLogs] = useState<boolean>(false)

  // Tipo de execução padrão ("ask" pergunta sempre | "full" acesso completo | "total" acesso total)
  const [executionMode, setExecutionMode] = useState<'ask' | 'full' | 'total'>('ask')
  const [isSavingExecutionMode, setIsSavingExecutionMode] = useState<boolean>(false)
  const [exportingBulk, setExportingBulk] = useState<boolean>(false)
  const [exportBulkFeedback, setExportBulkFeedback] = useState<string | null>(null)

  // Motor Híbrido (ACP vs Motor Nativo API)
  const [enginesState, setEnginesState] = useState<EnginesState | null>(null)
  const [selectedEngineId, setSelectedEngineId] = useState<string>('acp:agy')
  const [engineApiKey, setEngineApiKey] = useState<string>('')
  const [engineBaseURL, setEngineBaseURL] = useState<string>('')
  const [engineEffort, setEngineEffort] = useState<string>('high')
  const [engineSynthesisModel, setEngineSynthesisModel] = useState<string>('')
  const [engineWorkModel, setEngineWorkModel] = useState<string>('')
  const [stivetec, setStivetec] = useState<StivetecStatus | null>(null)
  const [stivetecBusy, setStivetecBusy] = useState<boolean>(false)
  const [engineUIMode, setEngineUIMode] = useState<'simple' | 'complete'>('simple')
  const [isSavingEngine, setIsSavingEngine] = useState<boolean>(false)
  const [engineFeedback, setEngineFeedback] = useState<string | null>(null)

  // CRUD de provedores personalizados
  const [customProviders, setCustomProviders] = useState<CustomProvider[]>([])
  const [editingProviderId, setEditingProviderId] = useState<string | null>(null)
  const [providerName, setProviderName] = useState<string>('')
  const [providerBaseURL, setProviderBaseURL] = useState<string>('')
  const [providerApiKey, setProviderApiKey] = useState<string>('')
  const [providerFormOpen, setProviderFormOpen] = useState<boolean>(false)
  const [providerError, setProviderError] = useState<string | null>(null)
  const [isSavingProvider, setIsSavingProvider] = useState<boolean>(false)

  // Diagnóstico
  const [diagnosticsInfo, setDiagnosticsInfo] = useState<DiagnosticsInfo | null>(null)
  const [isLoadingDiagnostics, setIsLoadingDiagnostics] = useState<boolean>(false)
  const [copiedReport, setCopiedReport] = useState<boolean>(false)

  // Arquivo de Instruções
  const [instructionFile, setInstructionFile] = useState<WorkspaceInstructionFile | null>(null)
  const [instructionContent, setInstructionContent] = useState<string>('')
  const [selectedInstructionName, setSelectedInstructionName] = useState<'GEMINI.md' | 'AGENTS.md'>('GEMINI.md')
  const [isLoadingInstruction, setIsLoadingInstruction] = useState<boolean>(false)
  const [isSavingInstruction, setIsSavingInstruction] = useState<boolean>(false)
  const [instructionToast, setInstructionToast] = useState<string | null>(null)

  // Arquivos modificados + diff (modo desenvolvedor)
  const [changedFiles, setChangedFiles] = useState<ChangedFile[]>([])
  const [changedFilesAvailable, setChangedFilesAvailable] = useState<boolean>(true)
  const [changedFilesReason, setChangedFilesReason] = useState<string | null>(null)
  const [isLoadingChangedFiles, setIsLoadingChangedFiles] = useState<boolean>(false)
  const [changedFilesError, setChangedFilesError] = useState<string | null>(null)
  const [selectedFile, setSelectedFile] = useState<string | null>(null)
  const [fileDiff, setFileDiff] = useState<{ oldText: string; newText: string } | null>(null)
  const [isLoadingDiff, setIsLoadingDiff] = useState<boolean>(false)
  const [editorError, setEditorError] = useState<string | null>(null)

  // Carrega configuração de runtime (DeveloperMode e UpdateChannel)
  const loadDevConfig = useCallback(async () => {
    try {
      const cfg = await getRuntimeConfig()
      setIsDeveloperMode(Boolean(cfg.developerMode))
      setDynamicMCP(cfg.nativeDynamicMCP !== false)
      setTelemetryEnabled(cfg.telemetry !== false)
      setUpdateChannel(cfg.updateChannel || 'stable')
      setAutoUpdateCheck(cfg.autoUpdateCheck !== false)
      setExecutionMode(
        cfg.defaultExecutionMode === 'full' ? 'full'
          : cfg.defaultExecutionMode === 'total' ? 'total'
          : 'ask'
      )
    } catch {
      // Ignora silenciosamente se o endpoint falhar
    }
  }, [])

  useEffect(() => {
    if (isOpen) {
      loadDevConfig()
      fetchEngines()
        .then((st) => {
          setEnginesState(st)
          setSelectedEngineId(st.activeEngineId || 'acp:agy')
          setEngineBaseURL(st.baseURL || '')
          setEngineEffort(st.reasoningEffort || 'high')
          setEngineSynthesisModel(st.synthesisModel || '')
          setEngineWorkModel(st.defaultModel || '')
          fetchStivetecStatus().then(setStivetec).catch(() => setStivetec(null))
          setEngineUIMode(st.uiMode === 'complete' ? 'complete' : 'simple')
          setEngineApiKey('')
          setEngineFeedback(null)
          setCustomProviders(st.customProviders || [])
        })
        .catch(() => {})
    }
  }, [isOpen, loadDevConfig])

  const resetProviderForm = () => {
    setEditingProviderId(null)
    setProviderName('')
    setProviderBaseURL('')
    setProviderApiKey('')
    setProviderError(null)
    setProviderFormOpen(false)
  }

  const handleEditProvider = (cp: CustomProvider) => {
    setEditingProviderId(cp.id)
    setProviderName(cp.name)
    setProviderBaseURL(cp.baseURL)
    // A chave nunca volta em claro: campo vazio preserva a salva no backend.
    setProviderApiKey('')
    setProviderError(null)
    setProviderFormOpen(true)
  }

  const handleSaveProvider = async () => {
    if (isSavingProvider) return
    setProviderError(null)
    if (!providerName.trim() || !providerBaseURL.trim()) {
      setProviderError('Nome e Base URL são obrigatórios.')
      return
    }
    setIsSavingProvider(true)
    try {
      const res = await saveCustomProvider({
        id: editingProviderId || undefined,
        name: providerName.trim(),
        baseURL: providerBaseURL.trim(),
        apiKey: providerApiKey.trim() || undefined
      })
      setCustomProviders(res.providers || [])
      // Recarrega o catálogo para o novo item aparecer no seletor.
      const st = await fetchEngines()
      setEnginesState(st)
      setCustomProviders(st.customProviders || res.providers || [])
      resetProviderForm()
    } catch (err: unknown) {
      setProviderError(err instanceof Error ? err.message : 'Falha ao salvar provedor')
    } finally {
      setIsSavingProvider(false)
    }
  }

  const handleDeleteProvider = async (cp: CustomProvider) => {
    if (!window.confirm(`Excluir o provedor "${cp.name}"?`)) return
    setProviderError(null)
    try {
      const providers = await deleteCustomProvider(cp.id)
      setCustomProviders(providers)
      const st = await fetchEngines()
      setEnginesState(st)
      setSelectedEngineId(st.activeEngineId || 'acp:agy')
      if (editingProviderId === cp.id) resetProviderForm()
    } catch (err: unknown) {
      setProviderError(err instanceof Error ? err.message : 'Falha ao excluir provedor')
    }
  }

  const handleSaveEngine = async () => {
    setIsSavingEngine(true)
    setEngineFeedback(null)
    try {
      const updated = await selectEngine({
        engineId: selectedEngineId,
        baseURL: engineBaseURL,
        apiKey: engineApiKey || undefined,
        reasoningEffort: engineEffort,
        uiMode: engineUIMode,
        synthesisModel: engineSynthesisModel.trim(),
        defaultModel: engineWorkModel.trim()
      })
      setEnginesState(updated)
      setEngineApiKey('')
      setEngineFeedback('Motor atualizado e modelos recarregados.')
      onEngineChanged?.()
    } catch (err: unknown) {
      setEngineFeedback(err instanceof Error ? err.message : 'Falha ao atualizar motor')
    } finally {
      setIsSavingEngine(false)
    }
  }

  // Alterna o Modo Desenvolvedor
  const handleToggleDeveloperMode = async () => {
    setIsSavingDevConfig(true)
    const nextVal = !isDeveloperMode
    try {
      await updateRuntimeConfig({ developerMode: nextVal })
      setIsDeveloperMode(nextVal)
      if (window.go?.main?.App?.SetDeveloperMode) {
        await window.go.main.App.SetDeveloperMode(nextVal).catch(() => {})
      }
    } catch (err) {
      console.error('Falha ao alternar modo desenvolvedor:', err)
    } finally {
      setIsSavingDevConfig(false)
    }
  }

  // Define o tipo de execução padrão para novas conversas
  const handleChangeExecutionMode = async (mode: 'ask' | 'full' | 'total') => {
    if (mode === executionMode || isSavingExecutionMode) return
    setIsSavingExecutionMode(true)
    try {
      await updateRuntimeConfig({ defaultExecutionMode: mode })
      setExecutionMode(mode)
    } catch (err) {
      console.error('Falha ao atualizar tipo de execução:', err)
    } finally {
      setIsSavingExecutionMode(false)
    }
  }

  // Alterna o Canal de Atualizações
  const handleChangeChannel = async (newChannel: string) => {
    setIsSavingDevConfig(true)
    try {
      await updateRuntimeConfig({ updateChannel: newChannel })
      setUpdateChannel(newChannel)
    } catch (err) {
      console.error('Falha ao atualizar canal:', err)
    } finally {
      setIsSavingDevConfig(false)
    }
  }

  // Carrega dados de diagnóstico
  const loadDiagnostics = useCallback(async () => {
    setIsLoadingDiagnostics(true)
    try {
      const info = await fetchDiagnostics()
      setDiagnosticsInfo(info)
    } catch (err) {
      console.error('Falha ao carregar diagnósticos:', err)
    } finally {
      setIsLoadingDiagnostics(false)
    }
  }, [])

  // Carrega arquivo de instruções do workspace
  const loadWorkspaceInstruction = useCallback(async () => {
    setIsLoadingInstruction(true)
    try {
      const res = await getWorkspaceInstructionFile(cwd)
      setInstructionFile(res)
      setInstructionContent(res.content)
      if (res.filename === 'AGENTS.md' || res.filename === 'GEMINI.md') {
        setSelectedInstructionName(res.filename)
      }
    } catch (err) {
      console.error('Falha ao carregar arquivo de instruções:', err)
    } finally {
      setIsLoadingInstruction(false)
    }
  }, [cwd])

  // Salva arquivo de instruções do workspace
  const handleSaveInstruction = async () => {
    if (!cwd) return
    setIsSavingInstruction(true)
    try {
      await saveWorkspaceInstructionFile(cwd, selectedInstructionName, instructionContent)
      setInstructionToast('Arquivo de instruções salvo com sucesso!')
      setTimeout(() => setInstructionToast(null), 3000)
    } catch (err) {
      setInstructionToast(err instanceof Error ? err.message : 'Falha ao salvar arquivo')
      setTimeout(() => setInstructionToast(null), 4000)
    } finally {
      setIsSavingInstruction(false)
    }
  }

  // Copia relatório de diagnóstico em 1 clique
  const handleCopyReport = () => {
    if (diagnosticsInfo?.report) {
      navigator.clipboard.writeText(diagnosticsInfo.report)
      setCopiedReport(true)
      setTimeout(() => setCopiedReport(false), 2500)
    }
  }

  // Lista os arquivos modificados do workspace (git status)
  const loadChangedFiles = useCallback(async () => {
    setIsLoadingChangedFiles(true)
    setChangedFilesError(null)
    try {
      const res = await fetchChangedFiles(cwd)
      setChangedFiles(res.files ?? [])
      setChangedFilesAvailable(Boolean(res.available))
      setChangedFilesReason(res.reason ?? null)
      // Seleciona o primeiro arquivo automaticamente para já mostrar o diff.
      if (res.files && res.files.length > 0) {
        setSelectedFile(res.files[0].path)
      } else {
        setSelectedFile(null)
        setFileDiff(null)
      }
    } catch (err) {
      setChangedFilesError(err instanceof Error ? err.message : 'Falha ao listar arquivos')
      setChangedFiles([])
    } finally {
      setIsLoadingChangedFiles(false)
    }
  }, [cwd])

  // Abre o diff de um arquivo da lista
  const openFileDiff = useCallback(
    async (path: string) => {
      setIsLoadingDiff(true)
      setFileDiff(null)
      try {
        const res = await fetchFileDiff(path, cwd)
        setFileDiff({ oldText: res.oldText, newText: res.newText })
      } catch {
        setFileDiff(null)
      } finally {
        setIsLoadingDiff(false)
      }
    },
    [cwd]
  )

  // Abre um caminho (arquivo ou pasta) no VS Code
  const handleOpenInEditor = useCallback(async (path: string) => {
    setEditorError(null)
    try {
      await openInEditor(path)
    } catch (err) {
      setEditorError(err instanceof Error ? err.message : 'Falha ao abrir no VS Code')
    }
  }, [])

  useEffect(() => {
    if (isOpen && activeTab === 'developer') {
      loadDiagnostics()
      loadWorkspaceInstruction()
      loadChangedFiles()
    }
  }, [isOpen, activeTab, loadDiagnostics, loadWorkspaceInstruction, loadChangedFiles])

  // Sempre que o arquivo selecionado mudar, carrega o diff.
  useEffect(() => {
    if (activeTab !== 'developer' || !selectedFile) return
    void openFileDiff(selectedFile)
  }, [activeTab, selectedFile, openFileDiff])

  useEffect(() => {
    if (isOpen && initialTab) {
      setActiveTab(initialTab)
    }
  }, [isOpen, initialTab])

  // Estado da aba MCP Servers
  const [mcpServers, setMcpServers] = useState<MCPServer[]>([])
  const [mcpAvailable, setMcpAvailable] = useState<boolean>(true)
  const [isLoadingMcp, setIsLoadingMcp] = useState<boolean>(false)
  const [mcpError, setMcpError] = useState<string | null>(null)
  const [toastError, setToastError] = useState<string | null>(null)
  const [togglingServer, setTogglingServer] = useState<string | null>(null)

  const loadMCPServers = useCallback(async () => {
    setIsLoadingMcp(true)
    setMcpError(null)
    setToastError(null)
    try {
      const res = await fetchMCPServers()
      setMcpServers(res.servers)
      setMcpAvailable(res.available)
    } catch (err: unknown) {
      setMcpError(err instanceof Error ? err.message : 'Falha ao consultar MCP')
    } finally {
      setIsLoadingMcp(false)
    }
  }, [])

  useEffect(() => {
    if (isOpen && activeTab === 'mcp') {
      loadMCPServers()
    }
  }, [isOpen, activeTab, loadMCPServers])

  // Estado da aba Skills
  const [skills, setSkills] = useState<Skill[]>([])
  const [skillGroups, setSkillGroups] = useState<SkillGroupInfo[]>([])
  const [skillPacks, setSkillPacks] = useState<SkillPackState[]>([])
  const [skillsLastSyncAt, setSkillsLastSyncAt] = useState<string | null>(null)
  const [skillsSyncError, setSkillsSyncError] = useState<string | null>(null)
  const [isSyncingSkills, setIsSyncingSkills] = useState<boolean>(false)
  const [togglingPackSlug, setTogglingPackSlug] = useState<string | null>(null)
  const [vaultDrafts, setVaultDrafts] = useState<Record<string, string>>({})
  const [vaultBusyKey, setVaultBusyKey] = useState<string | null>(null)
  const [skillsUserDir, setSkillsUserDir] = useState<string>('')
  const [skillsWorkspaceDir, setSkillsWorkspaceDir] = useState<string | null>(null)
  const [isLoadingSkills, setIsLoadingSkills] = useState<boolean>(false)
  const [skillsError, setSkillsError] = useState<string | null>(null)

  const loadSkills = useCallback(async () => {
    setIsLoadingSkills(true)
    setSkillsError(null)
    try {
      const res = await fetchSkills(cwd || undefined, true)
      setSkills(res.skills ?? [])
      setSkillGroups(res.groups ?? [])
      setSkillPacks(res.packs ?? [])
      setSkillsLastSyncAt(res.lastSyncAt ?? null)
      setSkillsSyncError(res.syncError ?? null)
      setSkillsUserDir(res.userDir ?? '')
      setSkillsWorkspaceDir(res.workspaceDir ?? null)
    } catch (err: unknown) {
      setSkillsError(err instanceof Error ? err.message : 'Falha ao consultar skills')
    } finally {
      setIsLoadingSkills(false)
    }
  }, [cwd])

  const handleSyncSkills = useCallback(async () => {
    setIsSyncingSkills(true)
    setSkillsSyncError(null)
    try {
      const res = await syncSkillPacks()
      if (!res.ok && res.error) {
        setSkillsSyncError(res.error)
      }
      await loadSkills()
    } catch (err: unknown) {
      setSkillsSyncError(err instanceof Error ? err.message : 'Falha ao sincronizar pacotes')
    } finally {
      setIsSyncingSkills(false)
    }
  }, [loadSkills])

  const handleToggleSkillPack = useCallback(async (slug: string, enabled: boolean) => {
    setTogglingPackSlug(slug)
    setSkillsSyncError(null)
    try {
      await toggleSkillPack(slug, enabled)
      await loadSkills()
    } catch (err: unknown) {
      setSkillsSyncError(err instanceof Error ? err.message : 'Falha ao alterar pacote')
    } finally {
      setTogglingPackSlug(null)
    }
  }, [loadSkills])

  const handleSaveVaultSecret = useCallback(async (skillSlug: string, id: number) => {
    const key = `${skillSlug}:${id}`
    const value = vaultDrafts[key] ?? ''
    if (!value) return
    setVaultBusyKey(key)
    setSkillsSyncError(null)
    try {
      await saveSkillVaultSecret(skillSlug, id, value)
      setVaultDrafts((prev) => {
        const next = { ...prev }
        delete next[key]
        return next
      })
      await loadSkills()
    } catch (err: unknown) {
      setSkillsSyncError(err instanceof Error ? err.message : 'Falha ao salvar credencial')
    } finally {
      setVaultBusyKey(null)
    }
  }, [vaultDrafts, loadSkills])

  const handleDeleteVaultSecret = useCallback(async (skillSlug: string, id: number) => {
    const key = `${skillSlug}:${id}`
    setVaultBusyKey(key)
    setSkillsSyncError(null)
    try {
      await deleteSkillVaultSecret(skillSlug, id)
      await loadSkills()
    } catch (err: unknown) {
      setSkillsSyncError(err instanceof Error ? err.message : 'Falha ao remover credencial')
    } finally {
      setVaultBusyKey(null)
    }
  }, [loadSkills])

  useEffect(() => {
    if (isOpen && activeTab === 'skills') {
      loadSkills()
    }
  }, [isOpen, activeTab, loadSkills])

  // Estado da aba Prompts
  const [savedPrompts, setSavedPrompts] = useState<SavedPrompt[]>([])
  const [isLoadingPrompts, setIsLoadingPrompts] = useState<boolean>(false)
  const [promptsError, setPromptsError] = useState<string | null>(null)
  const [editingPromptId, setEditingPromptId] = useState<string | null>(null)
  const [formTitle, setFormTitle] = useState<string>('')
  const [formContent, setFormContent] = useState<string>('')
  const [isSavingPrompt, setIsSavingPrompt] = useState<boolean>(false)
  const [deletingPromptId, setDeletingPromptId] = useState<string | null>(null)

  const loadSavedPrompts = useCallback(async () => {
    setIsLoadingPrompts(true)
    setPromptsError(null)
    try {
      const res = await fetchSavedPrompts()
      setSavedPrompts(res ?? [])
    } catch (err: unknown) {
      setPromptsError(err instanceof Error ? err.message : 'Falha ao carregar prompts')
    } finally {
      setIsLoadingPrompts(false)
    }
  }, [])

  useEffect(() => {
    if (isOpen) {
      loadSavedPrompts()
    }
  }, [isOpen, loadSavedPrompts])

  const handleSavePrompt = async (e?: React.FormEvent) => {
    if (e) e.preventDefault()
    const title = formTitle.trim()
    const content = formContent.trim()
    if (!title || !content) return

    setIsSavingPrompt(true)
    setPromptsError(null)
    try {
      if (editingPromptId) {
        const updated = await updateSavedPrompt(editingPromptId, { title, content })
        if (updated) {
          setSavedPrompts((prev) => prev.map((p) => (p.id === editingPromptId ? updated : p)))
          setEditingPromptId(null)
          setFormTitle('')
          setFormContent('')
        }
      } else {
        const created = await createSavedPrompt(title, content)
        if (created) {
          setSavedPrompts((prev) => [created, ...prev])
          setFormTitle('')
          setFormContent('')
        }
      }
    } catch (err: unknown) {
      setPromptsError(err instanceof Error ? err.message : 'Erro ao salvar prompt')
    } finally {
      setIsSavingPrompt(false)
    }
  }

  const handleStartEdit = (p: SavedPrompt) => {
    setEditingPromptId(p.id)
    setFormTitle(p.title)
    setFormContent(p.content)
    setDeletingPromptId(null)
  }

  const handleCancelEdit = () => {
    setEditingPromptId(null)
    setFormTitle('')
    setFormContent('')
  }

  const handleDeletePrompt = async (id: string) => {
    if (deletingPromptId === id) {
      try {
        const ok = await deleteSavedPrompt(id)
        if (ok) {
          setSavedPrompts((prev) => prev.filter((p) => p.id !== id))
          if (editingPromptId === id) {
            handleCancelEdit()
          }
        }
      } catch (err: unknown) {
        setPromptsError(err instanceof Error ? err.message : 'Erro ao excluir prompt')
      } finally {
        setDeletingPromptId(null)
      }
    } else {
      setDeletingPromptId(id)
    }
  }

  const handleToggle = async (server: MCPServer) => {
    const prevStatus = server.status
    const newEnable = prevStatus !== 'enabled'
    const newStatus = newEnable ? 'enabled' : 'disabled'

    // Atualização otimista na lista
    setMcpServers((prev) =>
      prev.map((s) => (s.name === server.name ? { ...s, status: newStatus } : s))
    )
    setTogglingServer(server.name)
    setToastError(null)

    try {
      const result = await toggleMCPServer(server.name, newEnable)
      setMcpServers((prev) =>
        prev.map((s) =>
          s.name === server.name
            ? { ...s, status: (result.status as 'enabled' | 'disabled' | 'other') || newStatus }
            : s
        )
      )
    } catch (err: unknown) {
      // Rollback em erro
      setMcpServers((prev) =>
        prev.map((s) => (s.name === server.name ? { ...s, status: prevStatus } : s))
      )
      setToastError(err instanceof Error ? err.message : 'Erro ao alterar servidor')
    } finally {
      setTogglingServer(null)
    }
  }

  if (!isOpen) return null

  const activeCount = mcpServers.filter((s) => s.status === 'enabled').length
  const totalCount = mcpServers.length

  const sectionMeta: Record<SettingsTab, { title: string; subtitle: string }> = {
    general: {
      title: 'Geral',
      subtitle: 'Motor de IA, modo de execução padrão, aparência, bandeja e backup.'
    },
    mcp: {
      title: 'MCP Servers',
      subtitle: 'Gerencie servidores Model Context Protocol ativos no ACP e no motor nativo.'
    },
    skills: {
      title: 'Skills',
      subtitle: 'Instruções reutilizáveis descobertas no perfil global e no workspace ativo.'
    },
    prompts: {
      title: 'Prompts Salvos',
      subtitle: 'Crie e organize prompts rápidos acessíveis via @ na barra de mensagem.'
    },
    schedules: {
      title: 'Automações',
      subtitle: 'Tarefas agendadas e execuções recorrentes automáticas em segundo plano.'
    },
    telegram: {
      title: 'Bot Telegram',
      subtitle: 'Controle remoto do agente e envio de mídias diretamente pelo Telegram.'
    },
    browser: {
      title: 'Navegador (Browser Bridge)',
      subtitle: 'Configure a extensão e a política de automação do navegador real.'
    },
    developer: {
      title: 'Desenvolvedor',
      subtitle: 'Diagnóstico do sistema, canal de atualizações, diffs locais e GEMINI.md/AGENTS.md.'
    }
  }

  const navItems: Array<{
    id: SettingsTab
    label: string
    icon: React.ReactNode
    badge?: string | number
    isDev?: boolean
  }> = [
    { id: 'general', label: 'Geral', icon: <SettingsIcon size={16} /> },
    { id: 'mcp', label: 'MCP Servers', icon: <ToolIcon size={16} />, badge: mcpServers.length > 0 ? activeCount : undefined },
    { id: 'skills', label: 'Skills', icon: <ZapIcon size={16} />, badge: skills.length > 0 ? skills.length : undefined },
    { id: 'prompts', label: 'Prompts', icon: <PenIcon size={16} />, badge: savedPrompts.length > 0 ? savedPrompts.length : undefined },
    { id: 'schedules', label: 'Automações', icon: <ClockIcon size={16} /> },
    { id: 'telegram', label: 'Bot Telegram', icon: <SendIcon size={16} /> },
    { id: 'browser', label: 'Navegador', icon: <GlobeIcon size={16} /> },
    ...(isDeveloperMode
      ? [{ id: 'developer' as SettingsTab, label: 'Desenvolvedor', icon: <TerminalIcon size={16} />, badge: 'DEV', isDev: true }]
      : [])
  ]

  const currentMeta = sectionMeta[activeTab] || sectionMeta.general

  return (
    <div className="settings-fullscreen-root" role="dialog" aria-modal="true" aria-label="Configurações">
      {/* Rail lateral esquerda (estilo DeepSeek Harness) */}
      <aside className="settings-fullscreen-rail">
        <button type="button" onClick={onClose} className="settings-fullscreen-back">
          <span style={{ display: 'inline-flex', transform: 'rotate(180deg)' }}>
            <ChevronRightIcon size={15} />
          </span>
          <span>Voltar ao chat</span>
        </button>

        <div className="settings-fullscreen-rail-title">Configurações</div>

        <nav className="settings-fullscreen-nav" aria-label="Seções de configurações">
          {navItems.map((item) => {
            const active = activeTab === item.id
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => setActiveTab(item.id)}
                className={`settings-fullscreen-nav-item${active ? ' active' : ''}`}
                aria-current={active ? 'page' : undefined}
              >
                <span style={{ display: 'inline-flex', color: item.isDev && active ? 'var(--accent-blue)' : 'inherit' }}>
                  {item.icon}
                </span>
                <span className="settings-fullscreen-nav-label">{item.label}</span>
                {item.badge !== undefined && (
                  <span
                    className="settings-fullscreen-nav-badge"
                    style={
                      item.isDev
                        ? { backgroundColor: 'rgba(59, 130, 246, 0.2)', color: 'var(--accent-blue)', fontWeight: 700 }
                        : undefined
                    }
                  >
                    {item.badge}
                  </span>
                )}
              </button>
            )
          })}
        </nav>

        <div className="settings-fullscreen-rail-footer">
          <span style={{ fontFamily: 'var(--font-mono)' }}>127.0.0.1:{port || 8399}</span>
          <span>Pressione Esc para fechar</span>
        </div>
      </aside>

      {/* Conteúdo principal em tela cheia */}
      <section className="settings-fullscreen-main">
        <header className="settings-fullscreen-header">
          <div className="settings-fullscreen-header-inner">
            <div style={{ minWidth: 0 }}>
              <h2 style={{ fontSize: 20, fontWeight: 600, color: 'var(--text-primary)', lineHeight: 1.25 }}>
                {currentMeta.title}
              </h2>
              <p style={{ fontSize: 13, color: 'var(--text-muted)', marginTop: 4 }}>
                {currentMeta.subtitle}
              </p>
            </div>
            <button
              type="button"
              onClick={onClose}
              className="settings-fullscreen-close"
              title="Fechar configurações (Esc)"
            >
              <CloseIcon size={15} />
              <span>Fechar</span>
            </button>
          </div>
        </header>

        <div className="settings-fullscreen-body">
          <div className="settings-fullscreen-container">

        {/* Conteúdo da Aba Geral */}
        {activeTab === 'general' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
            <div>
              <label style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Agente ACP Configurado
              </label>
              <div
                style={{
                  marginTop: 6,
                  padding: '10px 12px',
                  borderRadius: 8,
                  backgroundColor: 'var(--bg-sidebar)',
                  border: '1px solid var(--border-subtle)',
                  fontFamily: 'var(--font-mono)',
                  fontSize: 13,
                  color: 'var(--text-primary)'
                }}
              >
                {agentCmd || 'antigravity-cli (padrão)'}
              </div>
            </div>

            <div>
              <label style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Porta do Servidor Local
              </label>
              <div
                style={{
                  marginTop: 6,
                  padding: '10px 12px',
                  borderRadius: 8,
                  backgroundColor: 'var(--bg-sidebar)',
                  border: '1px solid var(--border-subtle)',
                  fontFamily: 'var(--font-mono)',
                  fontSize: 13,
                  color: 'var(--text-primary)'
                }}
              >
                127.0.0.1:{port || 8399}
              </div>
            </div>

            <div>
              <label style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Tema da Interface
              </label>
              <div style={{ marginTop: 8, display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <span style={{ fontSize: 14, color: 'var(--text-primary)' }}>
                  Modo {theme === 'dark' ? 'Escuro' : 'Claro'}
                </span>
                <button
                  type="button"
                  onClick={onToggleTheme}
                  style={{
                    padding: '8px 16px',
                    borderRadius: 20,
                    backgroundColor: 'var(--bg-pill)',
                    border: '1px solid var(--border-card)',
                    color: 'var(--text-primary)',
                    fontSize: 13,
                    fontWeight: 500
                  }}
                >
                  Alternar para {theme === 'dark' ? 'Claro' : 'Escuro'}
                </button>
              </div>
            </div>

            <div>
              <label style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Layout da Interface (Modo Simples vs Padrão DeepSeek)
              </label>
              <div style={{ marginTop: 8, display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
                {([
                  { id: 'simple' as const, title: 'Modo Simples', desc: 'Visual clássico focado apenas no chat.' },
                  { id: 'complete' as const, title: 'Modo Completo (DeepSeek)', desc: 'Cabeçalho de workspace, inspetor de diffs/subagentes/tokens e atalhos.' }
                ]).map((opt) => {
                  const sel = engineUIMode === opt.id
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      onClick={async () => {
                        setEngineUIMode(opt.id)
                        try {
                          const updated = await selectEngine({
                            engineId: enginesState?.activeEngineId || selectedEngineId,
                            uiMode: opt.id
                          })
                          setEnginesState(updated)
                          onEngineChanged?.()
                        } catch {
                          // fallback aplicado ao salvar motor
                        }
                      }}
                      style={{
                        textAlign: 'left',
                        padding: '10px 12px',
                        borderRadius: 8,
                        backgroundColor: sel ? 'rgba(66, 133, 244, 0.1)' : 'var(--bg-sidebar)',
                        border: `1.5px solid ${sel ? 'var(--accent-blue)' : 'var(--border-subtle)'}`,
                        cursor: 'pointer',
                        display: 'flex',
                        flexDirection: 'column',
                        gap: 3
                      }}
                    >
                      <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>{opt.title}</span>
                      <span style={{ fontSize: 11.5, color: 'var(--text-muted)', lineHeight: 1.35 }}>{opt.desc}</span>
                    </button>
                  )
                })}
              </div>
            </div>

            <div>
              <label style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Motor de IA & Provedor (Híbrido)
              </label>
              <div
                style={{
                  marginTop: 6,
                  padding: '12px 14px',
                  borderRadius: 8,
                  backgroundColor: 'var(--bg-sidebar)',
                  border: '1px solid var(--border-subtle)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 10
                }}
              >
                <select
                  value={selectedEngineId}
                  onChange={(e) => setSelectedEngineId(e.target.value)}
                  style={{
                    padding: '8px 10px',
                    borderRadius: 6,
                    border: '1px solid var(--border-subtle)',
                    backgroundColor: 'var(--bg-app)',
                    color: 'var(--text-primary)',
                    fontSize: 13
                  }}
                >
                  <optgroup label="Agentes ACP">
                    {(enginesState?.engines || []).filter((e) => e.type === 'acp').map((eng) => (
                      <option key={eng.id} value={eng.id} disabled={!eng.installed}>
                        {eng.label}{eng.installed ? '' : ' (não encontrado)'}
                      </option>
                    ))}
                  </optgroup>
                  <optgroup label="Motor Nativo (API)">
                    {(enginesState?.engines || []).filter((e) => e.type === 'native').map((eng) => (
                      <option key={eng.id} value={eng.id}>{eng.label}</option>
                    ))}
                  </optgroup>
                </select>

                {selectedEngineId.startsWith('native:custom:') && (
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'space-between',
                      gap: 10,
                      padding: '8px 10px',
                      borderRadius: 6,
                      backgroundColor: 'var(--bg-pill)',
                      border: '1px solid var(--border-subtle)'
                    }}
                  >
                    <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                      {(() => {
                        const id = selectedEngineId.replace('native:custom:', '')
                        const cp = customProviders.find((p) => p.id === id)
                        if (!cp) return 'Provedor não encontrado'
                        return `${cp.baseURL} · ${cp.hasApiKey ? `chave ${cp.apiKeyPreview}` : 'sem chave'}`
                      })()}
                    </span>
                    <button
                      type="button"
                      onClick={() => {
                        const id = selectedEngineId.replace('native:custom:', '')
                        const cp = customProviders.find((p) => p.id === id)
                        if (cp) handleEditProvider(cp)
                      }}
                      style={{
                        padding: '5px 10px',
                        borderRadius: 6,
                        backgroundColor: 'transparent',
                        border: '1px solid var(--border-card)',
                        color: 'var(--text-primary)',
                        fontSize: 12,
                        cursor: 'pointer',
                        whiteSpace: 'nowrap'
                      }}
                    >
                      Editar
                    </button>
                  </div>
                )}

                {selectedEngineId.startsWith('native:') && !selectedEngineId.startsWith('native:custom:') && (
                  <input
                    type="password"
                    value={engineApiKey}
                    onChange={(e) => setEngineApiKey(e.target.value)}
                    placeholder={
                      enginesState?.hasApiKey
                        ? `API Key salva (${enginesState.apiKeyPreview}) — digite para substituir`
                        : 'API Key (ex.: sk-... para DeepSeek)'
                    }
                    style={{
                      padding: '8px 10px',
                      borderRadius: 6,
                      border: '1px solid var(--border-subtle)',
                      backgroundColor: 'var(--bg-app)',
                      color: 'var(--text-primary)',
                      fontSize: 13
                    }}
                  />
                )}

                {selectedEngineId === 'native:stivetec' && (
                  <div
                    style={{
                      display: 'flex', flexDirection: 'column', gap: 8,
                      padding: '10px 12px', borderRadius: 8,
                      backgroundColor: 'var(--bg-card)',
                      border: '1px solid var(--border-subtle)'
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
                      <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-primary)' }}>
                        Tokens Stivetec
                      </span>
                      <span style={{
                        fontSize: 11, fontWeight: 600,
                        color: stivetec?.usage?.limitReached ? "var(--status-failed)" : "var(--status-completed)"
                      }}>
                        {stivetec?.available ? `plano ${stivetec.plan}` : 'indisponível'}
                      </span>
                    </div>

                    {stivetec?.usage && (
                      <>
                        <div style={{ fontSize: 11.5, color: 'var(--text-secondary)' }}>
                          {stivetec.usage.tokens.toLocaleString('pt-BR')} tokens neste mês
                          {stivetec.usage.requests > 0 ? ` · ${stivetec.usage.requests} requisições` : ''}
                        </div>
                        <div style={{ height: 6, borderRadius: 3, backgroundColor: 'var(--bg-pill)', overflow: 'hidden' }}>
                          <div style={{
                            // Mínimo visível de 1%: com custo baixo o arredondamento
                            // deixaria a barra vazia mesmo havendo consumo real.
                            width: `${Math.max((stivetec.usage.costPercentTenths ?? 0) > 0 ? 1 : 0, Math.min(100, stivetec.usage.costPercent))}%`,
                            height: '100%',
                            backgroundColor: stivetec.usage.costPercent >= 100
                              ? 'var(--status-failed)'
                              : stivetec.usage.costPercent >= 80
                                ? 'var(--status-progress)'
                                : 'var(--accent-blue)'
                          }} />
                        </div>
                        <span style={{ fontSize: 11, color: 'var(--text-muted)' }}>
                          {(stivetec.usage.costPercentTenths ?? 0) >= 800
                            ? 'Aproximando do limite do plano.'
                            : (() => {
                                // Percentual usado em décimos: evita "100% disponível"
                                // quando já houve consumo pequeno.
                                const used = ((stivetec.usage.costPercentTenths ?? 0) / 10).toFixed(1).replace('.', ',')
                                const free = 100 - (stivetec.usage.costPercentTenths ?? 0) / 10
                                return used === '0,0'
                                  ? '100% do plano disponível.'
                                  : `${used}% do plano usado · ${free.toFixed(1).replace('.', ',')}% disponível.`
                              })()}
                        </span>
                      </>
                    )}

                    {stivetec?.defaultModel && (
                      <span style={{ fontSize: 11, color: 'var(--text-muted)' }}>
                        Modelo padrão do plano:{' '}
                        <code style={{ fontSize: 11, fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>
                          {stivetec.defaultModel}
                        </code>
                      </span>
                    )}

                    {stivetec?.error && (
                      <span style={{ fontSize: 11.5, color: 'var(--status-failed)', lineHeight: 1.4 }}>
                        {stivetec.error}
                      </span>
                    )}

                    <button
                      type="button"
                      disabled={stivetecBusy}
                      onClick={async () => {
                        setStivetecBusy(true)
                        try {
                          await syncStivetecCredential()
                          setStivetec(await fetchStivetecStatus())
                        } catch {
                          setStivetec(await fetchStivetecStatus().catch(() => null))
                        } finally {
                          setStivetecBusy(false)
                        }
                      }}
                      style={{
                        alignSelf: 'flex-start',
                        padding: '5px 11px', borderRadius: 6,
                        backgroundColor: 'transparent',
                        border: '1px solid var(--border-card)',
                        color: 'var(--text-primary)',
                        fontSize: 11.5,
                        cursor: stivetecBusy ? 'default' : 'pointer'
                      }}
                    >
                      {stivetecBusy ? 'Sincronizando…' : 'Sincronizar credencial'}
                    </button>
                  </div>
                )}

                {selectedEngineId.startsWith('native:') && (
                  <>
                    <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                      <span style={{ fontSize: 12, color: 'var(--text-muted)' }}>Modelo de trabalho</span>
                      <input
                        type="text"
                        value={engineWorkModel}
                        onChange={(e) => setEngineWorkModel(e.target.value)}
                        placeholder="ex.: openrouter/deepseek/deepseek-v4-flash-0731"
                        style={providerInputStyle}
                      />
                      <span style={{ fontSize: 11, color: 'var(--text-muted)', lineHeight: 1.35 }}>
                        Executa as ferramentas. Precisa de tool calling nativo no provedor.
                      </span>
                    </div>

                    <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                      <span style={{ fontSize: 12, color: 'var(--text-muted)' }}>Modelo de síntese (opcional)</span>
                      <input
                        type="text"
                        value={engineSynthesisModel}
                        onChange={(e) => setEngineSynthesisModel(e.target.value)}
                        placeholder="vazio = desligado"
                        style={providerInputStyle}
                      />
                      <span style={{ fontSize: 11, color: 'var(--text-muted)', lineHeight: 1.35 }}>
                        Escreve a resposta final, sem ferramentas, a partir do que foi observado.
                        Use um modelo barato. Vazio mantém o comportamento normal.
                      </span>
                    </div>

                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
                      <span style={{ fontSize: 12, color: 'var(--text-muted)' }}>Esforço de raciocínio (Thinking)</span>
                      <select
                        value={engineEffort}
                        onChange={(e) => setEngineEffort(e.target.value)}
                        style={{
                          padding: '6px 10px',
                          borderRadius: 6,
                          border: '1px solid var(--border-subtle)',
                          backgroundColor: 'var(--bg-app)',
                          color: 'var(--text-primary)',
                          fontSize: 12
                        }}
                      >
                        <option value="off">Desligado</option>
                        <option value="low">Baixo</option>
                        <option value="medium">Médio</option>
                        <option value="high">Alto</option>
                      </select>
                    </div>
                  </>
                )}

                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
                  <span style={{ fontSize: 12, color: 'var(--text-muted)' }}>
                    {engineFeedback || 'Alterna entre agentes ACP e o motor nativo de API.'}
                  </span>
                  <button
                    type="button"
                    onClick={handleSaveEngine}
                    disabled={isSavingEngine}
                    style={{
                      padding: '7px 14px',
                      borderRadius: 8,
                      backgroundColor: 'var(--accent-blue)',
                      border: 'none',
                      color: '#fff',
                      fontSize: 12,
                      fontWeight: 600,
                      cursor: isSavingEngine ? 'default' : 'pointer',
                      whiteSpace: 'nowrap'
                    }}
                  >
                    {isSavingEngine ? 'Aplicando…' : 'Aplicar Motor'}
                  </button>
                </div>
              </div>
            </div>

            <div>
              <label style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Provedores Personalizados (OpenAI compatível)
              </label>
              <div
                style={{
                  marginTop: 8,
                  padding: '12px 14px',
                  borderRadius: 8,
                  backgroundColor: 'var(--bg-sidebar)',
                  border: '1px solid var(--border-subtle)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 10
                }}
              >
                {customProviders.length === 0 && !providerFormOpen && (
                  <span style={{ fontSize: 12.5, color: 'var(--text-muted)' }}>
                    Nenhum provedor cadastrado. Adicione um endpoint OpenAI compatível
                    (ex.: OpenAI, OmniRoute, OpenRouter) para reutilizá-lo.
                  </span>
                )}

                {customProviders.map((cp) => (
                  <div
                    key={cp.id}
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 10,
                      padding: '8px 10px',
                      borderRadius: 7,
                      backgroundColor: 'var(--bg-card)',
                      border: '1px solid var(--border-subtle)'
                    }}
                  >
                    <div style={{ flex: 1, minWidth: 0 }}>
                      <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                        {cp.name}
                        {selectedEngineId === `native:custom:${cp.id}` && (
                          <span style={{ marginLeft: 8, fontSize: 11, color: 'var(--accent-blue)', fontWeight: 500 }}>
                            ativo
                          </span>
                        )}
                      </div>
                      <div
                        style={{
                          fontSize: 11.5,
                          color: 'var(--text-muted)',
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                          whiteSpace: 'nowrap'
                        }}
                      >
                        {cp.baseURL} · {cp.hasApiKey ? `chave ${cp.apiKeyPreview}` : 'sem chave'}
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={() => handleEditProvider(cp)}
                      style={{
                        padding: '5px 10px',
                        borderRadius: 6,
                        backgroundColor: 'transparent',
                        border: '1px solid var(--border-card)',
                        color: 'var(--text-primary)',
                        fontSize: 11.5,
                        cursor: 'pointer'
                      }}
                    >
                      Editar
                    </button>
                    <button
                      type="button"
                      onClick={() => handleDeleteProvider(cp)}
                      style={{
                        padding: '5px 10px',
                        borderRadius: 6,
                        backgroundColor: 'transparent',
                        border: '1px solid var(--border-card)',
                        color: 'var(--status-failed)',
                        fontSize: 11.5,
                        cursor: 'pointer'
                      }}
                    >
                      Excluir
                    </button>
                  </div>
                ))}

                {providerFormOpen ? (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                    <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>
                      {editingProviderId ? 'Editar provedor' : 'Novo provedor'}
                    </div>
                    <input
                      type="text"
                      value={providerName}
                      onChange={(e) => setProviderName(e.target.value)}
                      placeholder="Nome (ex.: OmniRoute Local)"
                      style={providerInputStyle}
                    />
                    <input
                      type="text"
                      value={providerBaseURL}
                      onChange={(e) => setProviderBaseURL(e.target.value)}
                      placeholder="Base URL (ex.: http://localhost:20128/v1)"
                      style={providerInputStyle}
                    />
                    <input
                      type="password"
                      value={providerApiKey}
                      onChange={(e) => setProviderApiKey(e.target.value)}
                      placeholder={
                        editingProviderId
                          ? 'API Key — deixe vazio para manter a salva'
                          : 'API Key (opcional para endpoints locais)'
                      }
                      style={providerInputStyle}
                    />
                    {providerError && (
                      <span style={{ fontSize: 12, color: 'var(--status-failed)' }}>{providerError}</span>
                    )}
                    <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
                      <button
                        type="button"
                        onClick={resetProviderForm}
                        disabled={isSavingProvider}
                        style={{
                          padding: '6px 12px',
                          borderRadius: 7,
                          backgroundColor: 'transparent',
                          border: '1px solid var(--border-card)',
                          color: 'var(--text-primary)',
                          fontSize: 12,
                          cursor: 'pointer'
                        }}
                      >
                        Cancelar
                      </button>
                      <button
                        type="button"
                        onClick={handleSaveProvider}
                        disabled={isSavingProvider}
                        style={{
                          padding: '6px 14px',
                          borderRadius: 7,
                          backgroundColor: 'var(--accent-blue)',
                          border: 'none',
                          color: '#fff',
                          fontSize: 12,
                          fontWeight: 600,
                          cursor: isSavingProvider ? 'default' : 'pointer'
                        }}
                      >
                        {isSavingProvider ? 'Salvando…' : 'Salvar provedor'}
                      </button>
                    </div>
                  </div>
                ) : (
                  <button
                    type="button"
                    onClick={() => {
                      resetProviderForm()
                      setProviderFormOpen(true)
                    }}
                    style={{
                      alignSelf: 'flex-start',
                      padding: '6px 12px',
                      borderRadius: 7,
                      backgroundColor: 'transparent',
                      border: '1px dashed var(--border-card)',
                      color: 'var(--text-secondary)',
                      fontSize: 12,
                      cursor: 'pointer'
                    }}
                  >
                    + Adicionar provedor
                  </button>
                )}
              </div>
            </div>

            <div>
              <label style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Tipo de Execução do Agente
              </label>
              <div style={{ marginTop: 8, display: 'flex', flexDirection: 'column', gap: 8 }}>
                {([
                  {
                    id: 'ask' as const,
                    title: 'Perguntar sempre',
                    desc: 'O agente pede sua autorização antes de editar arquivos e rodar comandos.'
                  },
                  {
                    id: 'full' as const,
                    title: 'Acesso completo',
                    desc: 'Aprova edições e comandos seguros automaticamente; ainda pergunta antes de ações irreversíveis.'
                  },
                  {
                    id: 'total' as const,
                    title: 'Acesso total',
                    desc: 'Aceita automaticamente TODA solicitação de permissão (inclui ferramentas MCP), sem perguntar. Use com cautela.'
                  }
                ]).map((opt) => {
                  const selected = executionMode === opt.id
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      onClick={() => handleChangeExecutionMode(opt.id)}
                      disabled={isSavingExecutionMode}
                      style={{
                        display: 'flex',
                        alignItems: 'flex-start',
                        gap: 10,
                        textAlign: 'left',
                        padding: '10px 12px',
                        borderRadius: 8,
                        backgroundColor: selected ? 'rgba(66, 133, 244, 0.08)' : 'var(--bg-sidebar)',
                        border: `1.5px solid ${selected ? 'var(--accent-blue)' : 'var(--border-subtle)'}`,
                        cursor: isSavingExecutionMode ? 'wait' : 'pointer',
                        transition: 'border-color 0.15s, background 0.15s'
                      }}
                    >
                      <span
                        style={{
                          width: 16,
                          height: 16,
                          marginTop: 2,
                          borderRadius: '50%',
                          border: `2px solid ${selected ? 'var(--accent-blue)' : 'var(--border-card)'}`,
                          display: 'flex',
                          alignItems: 'center',
                          justifyContent: 'center',
                          flexShrink: 0
                        }}
                      >
                        {selected && (
                          <span style={{ width: 8, height: 8, borderRadius: '50%', backgroundColor: 'var(--accent-blue)' }} />
                        )}
                      </span>
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
                        <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>{opt.title}</span>
                        <span style={{ fontSize: 12, color: 'var(--text-muted)', lineHeight: 1.4 }}>{opt.desc}</span>
                      </div>
                    </button>
                  )
                })}
              </div>
              <div style={{ fontSize: 11, color: 'var(--text-muted)', marginTop: 6, lineHeight: 1.4 }}>
                Padrão para novas conversas. O seletor na barra de mensagem pode ajustar cada conversa individualmente.
              </div>
            </div>

            <div>
              <label style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Segundo Plano & Bandeja do Sistema
              </label>
              <div
                style={{
                  marginTop: 6,
                  padding: '10px 12px',
                  borderRadius: 8,
                  backgroundColor: 'var(--bg-sidebar)',
                  border: '1px solid var(--border-subtle)',
                  fontSize: 13,
                  color: 'var(--text-secondary)',
                  lineHeight: 1.5
                }}
              >
                Ao fechar a janela no botão <strong>X</strong>, o Gemini Desktop minimiza para a bandeja do sistema para manter o servidor do <strong>Browser Bridge (porta 9223)</strong> ativo e conectado aos seus navegadores.
              </div>
            </div>

            <div>
              <label style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Recursos Avançados
              </label>
              <div
                style={{
                  marginTop: 6,
                  padding: '12px 14px',
                  borderRadius: 8,
                  backgroundColor: 'var(--bg-sidebar)',
                  border: '1px solid var(--border-subtle)',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  gap: 12
                }}
              >
                <div>
                  <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)', display: 'flex', alignItems: 'center', gap: 6 }}>
                    <span>Modo Desenvolvedor</span>
                    {isDeveloperMode && (
                      <span style={{ fontSize: 10, padding: '2px 6px', borderRadius: 4, backgroundColor: 'rgba(59, 130, 246, 0.2)', color: 'var(--accent-blue)', fontWeight: 700 }}>
                        ATIVADO
                      </span>
                    )}
                  </div>
                  <div style={{ fontSize: 12, color: 'var(--text-muted)', marginTop: 2, lineHeight: 1.4 }}>
                    Habilita diagnóstico em 1 clique, canal de testes (dev) e editor de GEMINI.md/AGENTS.md.
                  </div>
                </div>
                <button
                  type="button"
                  onClick={handleToggleDeveloperMode}
                  disabled={isSavingDevConfig}
                  style={{
                    padding: '6px 14px',
                    borderRadius: 16,
                    backgroundColor: isDeveloperMode ? 'var(--accent-blue)' : 'var(--bg-pill)',
                    border: '1px solid ' + (isDeveloperMode ? 'var(--accent-blue)' : 'var(--border-card)'),
                    color: isDeveloperMode ? '#ffffff' : 'var(--text-primary)',
                    fontSize: 12,
                    fontWeight: 600,
                    cursor: 'pointer',
                    whiteSpace: 'nowrap'
                  }}
                >
                  {isDeveloperMode ? 'Ligado' : 'Desligado'}
                </button>
              </div>
            </div>

            {/* Backup e Exportação em Massa */}
            <div>
              <label style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Backup do Histórico
              </label>
              <div
                style={{
                  marginTop: 6,
                  padding: '10px 12px',
                  borderRadius: 8,
                  backgroundColor: 'var(--bg-sidebar)',
                  border: '1px solid var(--border-subtle)',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  gap: 12
                }}
              >
                <div>
                  <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                    Exportar Todas as Conversas (.zip)
                  </div>
                  <div style={{ fontSize: 12, color: 'var(--text-muted)', marginTop: 2, lineHeight: 1.4 }}>
                    {exportBulkFeedback || 'Gera um arquivo ZIP em Downloads com todas as conversas em Markdown e JSON.'}
                  </div>
                </div>
                <button
                  type="button"
                  disabled={exportingBulk}
                  onClick={async () => {
                    setExportingBulk(true)
                    setExportBulkFeedback(null)
                    try {
                      const res = await exportConversationsBulk()
                      setExportBulkFeedback(`${res.count} conversa(s) salva(s) em ${res.displayPath}`)
                    } catch (err) {
                      setExportBulkFeedback(err instanceof Error ? err.message : 'Falha ao exportar conversas')
                    } finally {
                      setExportingBulk(false)
                    }
                  }}
                  style={{
                    padding: '7px 14px',
                    borderRadius: 8,
                    backgroundColor: 'var(--bg-pill)',
                    border: '1px solid var(--border-card)',
                    color: 'var(--text-primary)',
                    fontSize: 12,
                    fontWeight: 600,
                    cursor: exportingBulk ? 'wait' : 'pointer',
                    whiteSpace: 'nowrap'
                  }}
                >
                  {exportingBulk ? 'Exportando...' : 'Exportar (.zip)'}
                </button>
              </div>
            </div>

            <div style={{ marginTop: 6, paddingTop: 14, borderTop: '1px solid var(--border-subtle)', display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <span style={{ fontSize: 12, color: 'var(--text-muted)' }}>
                Instância única ativa
              </span>
              <button
                type="button"
                onClick={() => {
                  if (typeof (window as any).go?.main?.App?.Quit === 'function') {
                    (window as any).go.main.App.Quit();
                  } else {
                    window.close();
                  }
                }}
                style={{
                  padding: '8px 16px',
                  borderRadius: 8,
                  backgroundColor: 'rgba(234, 67, 53, 0.1)',
                  border: '1px solid rgba(234, 67, 53, 0.3)',
                  color: 'var(--status-failed)',
                  fontSize: 13,
                  fontWeight: 500,
                  cursor: 'pointer'
                }}
              >
                Encerrar Aplicação
              </button>
            </div>
          </div>
        )}

        {/* Conteúdo da Aba MCP Servers */}
        {activeTab === 'mcp' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12, flex: 1, minHeight: 0 }}>
            {/* Header da seção MCP: contador e botão refresh */}
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <span style={{ fontSize: 13, fontWeight: 500, color: 'var(--text-secondary)' }}>
                {mcpAvailable ? `${activeCount} ativos / ${totalCount} servidores` : 'Gerenciamento MCP'}
              </span>
              <button
                type="button"
                onClick={loadMCPServers}
                disabled={isLoadingMcp}
                title="Atualizar lista de servidores MCP"
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 6,
                  padding: '5px 10px',
                  borderRadius: 12,
                  backgroundColor: 'var(--bg-pill)',
                  border: '1px solid var(--border-card)',
                  fontSize: 12,
                  color: 'var(--text-secondary)',
                  cursor: isLoadingMcp ? 'wait' : 'pointer'
                }}
              >
                <RefreshIcon size={14} className={isLoadingMcp ? 'animate-spin' : ''} />
                <span>Atualizar</span>
              </button>
            </div>

            {/* MCPs dinâmicos: reduz drasticamente os tokens por passo no motor nativo */}
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                gap: 10,
                padding: '10px 12px',
                borderRadius: 10,
                border: '1px solid var(--border-card)',
                backgroundColor: 'var(--bg-card)'
              }}
            >
              <div style={{ display: 'flex', flexDirection: 'column', gap: 2, minWidth: 0 }}>
                <span style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--text-primary)' }}>
                  MCPs sob demanda (economia de contexto)
                </span>
                <span style={{ fontSize: 11, color: 'var(--text-muted)', lineHeight: 1.4 }}>
                  No motor nativo, os MCPs ficam ativos mas fora do prompt até o agente pedir
                  (via `mcp_tools`). Evita reenviar dezenas de schemas em cada passo.
                </span>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={dynamicMCP}
                disabled={savingDynamicMCP}
                onClick={async () => {
                  const next = !dynamicMCP
                  setSavingDynamicMCP(true)
                  try {
                    await updateRuntimeConfig({ nativeDynamicMCP: next })
                    setDynamicMCP(next)
                  } catch (err) {
                    setToastError(err instanceof Error ? err.message : 'Falha ao salvar')
                  } finally {
                    setSavingDynamicMCP(false)
                  }
                }}
                title={dynamicMCP ? 'Desativar MCPs sob demanda' : 'Ativar MCPs sob demanda'}
                style={{
                  width: 42,
                  height: 24,
                  borderRadius: 12,
                  border: 'none',
                  backgroundColor: dynamicMCP ? 'var(--accent-blue)' : 'var(--bg-pill)',
                  cursor: savingDynamicMCP ? 'wait' : 'pointer',
                  position: 'relative',
                  flexShrink: 0,
                  transition: 'background 0.2s'
                }}
              >
                <span
                  style={{
                    position: 'absolute',
                    top: 3,
                    left: dynamicMCP ? 21 : 3,
                    width: 18,
                    height: 18,
                    borderRadius: '50%',
                    backgroundColor: dynamicMCP ? '#fff' : 'var(--text-muted)',
                    transition: 'left 0.2s'
                  }}
                />
              </button>
            </div>

            {/* Telemetria: heartbeat + erros anonimizados */}
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                gap: 10,
                padding: '10px 12px',
                borderRadius: 10,
                border: '1px solid var(--border-card)',
                backgroundColor: 'var(--bg-card)'
              }}
            >
              <div style={{ display: 'flex', flexDirection: 'column', gap: 2, minWidth: 0 }}>
                <span style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--text-primary)' }}>
                  Diagnóstico anônimo
                </span>
                <span style={{ fontSize: 11, color: 'var(--text-muted)', lineHeight: 1.4 }}>
                  Envia ao servidor apenas versão, sistema e mensagens de erro já anonimizadas
                  (sem caminhos, e-mails, tokens ou conteúdo de conversa). Ajuda a identificar
                  problemas e versões desatualizadas.
                </span>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={telemetryEnabled}
                disabled={savingTelemetry}
                onClick={async () => {
                  const next = !telemetryEnabled
                  setSavingTelemetry(true)
                  try {
                    await updateRuntimeConfig({ telemetry: next })
                    setTelemetryEnabled(next)
                  } catch (err) {
                    setToastError(err instanceof Error ? err.message : 'Falha ao salvar')
                  } finally {
                    setSavingTelemetry(false)
                  }
                }}
                title={telemetryEnabled ? 'Desativar diagnóstico anônimo' : 'Ativar diagnóstico anônimo'}
                style={{
                  width: 42,
                  height: 24,
                  borderRadius: 12,
                  border: 'none',
                  backgroundColor: telemetryEnabled ? 'var(--accent-blue)' : 'var(--bg-pill)',
                  cursor: savingTelemetry ? 'wait' : 'pointer',
                  position: 'relative',
                  flexShrink: 0,
                  transition: 'background 0.2s'
                }}
              >
                <span
                  style={{
                    position: 'absolute',
                    top: 3,
                    left: telemetryEnabled ? 21 : 3,
                    width: 18,
                    height: 18,
                    borderRadius: '50%',
                    backgroundColor: telemetryEnabled ? '#fff' : 'var(--text-muted)',
                    transition: 'left 0.2s'
                  }}
                />
              </button>
            </div>

            {/* Toast inline de erro */}
            {toastError && (
              <div
                style={{
                  padding: '8px 12px',
                  borderRadius: 8,
                  backgroundColor: 'rgba(234, 67, 53, 0.12)',
                  border: '1px solid var(--status-failed)',
                  color: 'var(--status-failed)',
                  fontSize: 12,
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  gap: 8
                }}
              >
                <span>{toastError}</span>
                <button
                  type="button"
                  onClick={() => setToastError(null)}
                  style={{ color: 'inherit', cursor: 'pointer', padding: 2 }}
                >
                  <CloseIcon size={13} />
                </button>
              </div>
            )}

            {/* Carregando */}
            {isLoadingMcp && mcpServers.length === 0 && (
              <div
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  gap: 8,
                  padding: '30px 16px',
                  fontSize: 13,
                  color: 'var(--text-muted)'
                }}
              >
                <SpinnerIcon size={16} /> Carregando servidores MCP...
              </div>
            )}

            {/* Erro geral na consulta */}
            {mcpError && !isLoadingMcp && (
              <div
                style={{
                  padding: '16px',
                  borderRadius: 8,
                  backgroundColor: 'rgba(234, 67, 53, 0.1)',
                  color: 'var(--status-failed)',
                  fontSize: 13,
                  textAlign: 'center'
                }}
              >
                {mcpError}
              </div>
            )}

            {/* Estado quando CLI agy não está disponível */}
            {!mcpAvailable && !isLoadingMcp && (
              <div
                style={{
                  padding: '24px 16px',
                  textAlign: 'center',
                  color: 'var(--text-muted)',
                  fontSize: 13,
                  backgroundColor: 'var(--bg-sidebar)',
                  borderRadius: 10,
                  border: '1px solid var(--border-subtle)',
                  lineHeight: 1.5
                }}
              >
                CLI agy não encontrado — gerenciamento MCP indisponível
              </div>
            )}

            {/* Lista estilo ZCode de servidores */}
            {mcpAvailable && !isLoadingMcp && mcpServers.length === 0 && !mcpError && (
              <div
                style={{
                  padding: '24px 16px',
                  textAlign: 'center',
                  color: 'var(--text-muted)',
                  fontSize: 13
                }}
              >
                Nenhum servidor MCP configurado no agy.
              </div>
            )}

            {mcpAvailable && mcpServers.length > 0 && (
              <div
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 8
                }}
              >
                {mcpServers.map((server) => {
                  const isEnabled = server.status === 'enabled'
                  const isToggling = togglingServer === server.name
                  const dotColor =
                    server.status === 'enabled'
                      ? 'var(--status-completed)'
                      : server.status === 'disabled'
                      ? 'var(--text-muted)'
                      : 'var(--status-progress)'

                  return (
                    <div
                      key={server.name}
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 12,
                        padding: '10px 12px',
                        backgroundColor: 'var(--bg-sidebar)',
                        border: '1px solid var(--border-subtle)',
                        borderRadius: 10,
                        transition: 'background-color 0.15s'
                      }}
                    >
                      <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0, flex: 1 }}>
                        {/* Status dot colorido */}
                        <div
                          title={`Status: ${server.status}`}
                          style={{
                            width: 8,
                            height: 8,
                            borderRadius: '50%',
                            backgroundColor: dotColor,
                            flexShrink: 0
                          }}
                        />

                        {/* Nome e badge do type */}
                        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                          <span style={{ fontWeight: 600, fontSize: 13, color: 'var(--text-primary)' }}>
                            {server.name}
                          </span>
                          <span
                            style={{
                              fontSize: 10,
                              textTransform: 'uppercase',
                              fontWeight: 600,
                              padding: '2px 6px',
                              borderRadius: 4,
                              backgroundColor: 'var(--bg-pill)',
                              color: 'var(--text-muted)'
                            }}
                          >
                            {server.type}
                          </span>
                        </div>

                        {/* Comando truncado com title */}
                        <span
                          title={server.command}
                          style={{
                            fontSize: 12,
                            color: 'var(--text-muted)',
                            overflow: 'hidden',
                            textOverflow: 'ellipsis',
                            whiteSpace: 'nowrap',
                            minWidth: 0,
                            flex: 1,
                            fontFamily: 'var(--font-mono)'
                          }}
                        >
                          {server.command}
                        </span>
                      </div>

                      {/* Switch por linha */}
                      <button
                        type="button"
                        role="switch"
                        aria-checked={isEnabled}
                        disabled={isToggling}
                        onClick={() => handleToggle(server)}
                        title={isEnabled ? 'Desativar servidor' : 'Ativar servidor'}
                        style={{
                          width: 36,
                          height: 20,
                          borderRadius: 10,
                          backgroundColor: isEnabled ? 'var(--accent-blue)' : 'var(--border-card)',
                          border: 'none',
                          padding: 2,
                          display: 'flex',
                          alignItems: 'center',
                          cursor: isToggling ? 'wait' : 'pointer',
                          position: 'relative',
                          transition: 'background-color 0.2s',
                          flexShrink: 0,
                          opacity: isToggling ? 0.6 : 1
                        }}
                      >
                        <div
                          style={{
                            width: 16,
                            height: 16,
                            borderRadius: '50%',
                            backgroundColor: '#ffffff',
                            transform: isEnabled ? 'translateX(16px)' : 'translateX(0px)',
                            transition: 'transform 0.2s',
                            boxShadow: '0 1px 3px rgba(0,0,0,0.3)'
                          }}
                        />
                      </button>
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        )}

        {/* Conteúdo da Aba Skills */}
        {activeTab === 'skills' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12, flex: 1, minHeight: 0 }}>
            {/* Header da seção Skills: contador e botões */}
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
              <span style={{ fontSize: 13, fontWeight: 500, color: 'var(--text-secondary)' }}>
                {skills.length} skill{skills.length === 1 ? '' : 's'} disponíve{skills.length === 1 ? 'l' : 'is'}
              </span>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <button
                  type="button"
                  onClick={handleSyncSkills}
                  disabled={isSyncingSkills || isLoadingSkills}
                  title="Sincronizar pacotes de skills da sua conta"
                  style={{
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 6,
                    padding: '5px 10px',
                    borderRadius: 12,
                    backgroundColor: 'var(--bg-pill)',
                    border: '1px solid var(--border-card)',
                    fontSize: 12,
                    color: 'var(--accent-blue)',
                    cursor: isSyncingSkills ? 'wait' : 'pointer'
                  }}
                >
                  <RefreshIcon size={14} className={isSyncingSkills ? 'animate-spin' : ''} />
                  <span>{isSyncingSkills ? 'Sincronizando...' : 'Sincronizar pacotes'}</span>
                </button>
                <button
                  type="button"
                  onClick={loadSkills}
                  disabled={isLoadingSkills}
                  title="Atualizar lista de skills"
                  style={{
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 6,
                    padding: '5px 10px',
                    borderRadius: 12,
                    backgroundColor: 'var(--bg-pill)',
                    border: '1px solid var(--border-card)',
                    fontSize: 12,
                    color: 'var(--text-secondary)',
                    cursor: isLoadingSkills ? 'wait' : 'pointer'
                  }}
                >
                  <RefreshIcon size={14} className={isLoadingSkills ? 'animate-spin' : ''} />
                  <span>Atualizar</span>
                </button>
              </div>
            </div>

            {/* Grupos & Pacotes da conta */}
            {(skillGroups.length > 0 || skillPacks.length > 0 || skillsSyncError) && (
              <div
                style={{
                  padding: '10px 12px',
                  borderRadius: 10,
                  backgroundColor: 'var(--bg-sidebar)',
                  border: '1px solid var(--border-subtle)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 8
                }}
              >
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 6 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                    <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-primary)' }}>
                      Pacotes da sua área
                    </span>
                    {skillGroups.map((g) => (
                      <span
                        key={g.slug}
                        style={{
                          fontSize: 11,
                          padding: '2px 8px',
                          borderRadius: 999,
                          backgroundColor: 'var(--bg-pill)',
                          color: 'var(--accent-blue)',
                          fontWeight: 600
                        }}
                      >
                        {g.name}
                      </span>
                    ))}
                  </div>
                  {skillsLastSyncAt && (
                    <span style={{ fontSize: 11, color: 'var(--text-muted)' }}>
                      Sync: {new Date(skillsLastSyncAt).toLocaleString('pt-BR', { dateStyle: 'short', timeStyle: 'short' })}
                    </span>
                  )}
                </div>

                {skillsSyncError && (
                  <div style={{ fontSize: 12, color: 'var(--status-failed)' }}>
                    {skillsSyncError}
                  </div>
                )}

                {skillPacks.length > 0 && (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    {skillPacks.map((pack) => {
                      const busy = togglingPackSlug === pack.slug
                      return (
                        <div
                          key={pack.slug}
                          style={{
                            padding: '8px 10px',
                            borderRadius: 8,
                            border: '1px solid var(--border-subtle)',
                            backgroundColor: 'var(--bg-card)',
                            display: 'flex',
                            alignItems: 'center',
                            justifyContent: 'space-between',
                            gap: 10
                          }}
                        >
                          <div style={{ minWidth: 0, flex: 1 }}>
                            <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                              <span style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--text-primary)' }}>
                                {pack.name}
                              </span>
                              <span style={{ fontSize: 10.5, fontFamily: 'var(--font-mono)', color: 'var(--text-muted)' }}>
                                v{pack.version}
                              </span>
                              {!pack.unlocked ? (
                                <span
                                  style={{
                                    fontSize: 10,
                                    padding: '1px 6px',
                                    borderRadius: 4,
                                    backgroundColor: 'rgba(249, 171, 0, 0.14)',
                                    color: '#b06000',
                                    fontWeight: 600
                                  }}
                                >
                                  Plano {pack.minPlan}
                                </span>
                              ) : pack.installed ? (
                                <span
                                  style={{
                                    fontSize: 10,
                                    padding: '1px 6px',
                                    borderRadius: 4,
                                    backgroundColor: 'rgba(15, 157, 88, 0.12)',
                                    color: 'var(--status-completed)',
                                    fontWeight: 600
                                  }}
                                >
                                  Instalado
                                </span>
                              ) : null}
                            </div>
                            {pack.description && (
                              <div style={{ fontSize: 11.5, color: 'var(--text-secondary)', marginTop: 2 }}>
                                {pack.description}
                              </div>
                            )}
                            {pack.skills && pack.skills.length > 0 && (
                              <div style={{ fontSize: 11, color: 'var(--text-muted)', marginTop: 3 }}>
                                Skills: {pack.skills.map((s) => `/${s.slug}`).join(', ')}
                              </div>
                            )}
                          </div>
                          {pack.unlocked && !pack.required && (
                            <button
                              type="button"
                              disabled={busy}
                              onClick={() => handleToggleSkillPack(pack.slug, !pack.installed)}
                              style={{
                                padding: '5px 10px',
                                borderRadius: 8,
                                border: '1px solid var(--border-card)',
                                backgroundColor: pack.installed ? 'var(--bg-pill)' : 'var(--accent-blue)',
                                color: pack.installed ? 'var(--text-secondary)' : '#fff',
                                fontSize: 11.5,
                                fontWeight: 600,
                                cursor: busy ? 'wait' : 'pointer',
                                whiteSpace: 'nowrap'
                              }}
                            >
                              {busy ? '...' : pack.installed ? 'Desativar' : 'Instalar'}
                            </button>
                          )}
                        </div>
                      )
                    })}
                  </div>
                )}
              </div>
            )}

            {/* Diretórios varridos */}
            <div
              style={{
                padding: '8px 12px',
                borderRadius: 8,
                backgroundColor: 'var(--bg-sidebar)',
                border: '1px solid var(--border-subtle)',
                fontSize: 11,
                color: 'var(--text-muted)',
                lineHeight: 1.6,
                fontFamily: 'var(--font-mono)'
              }}
            >
              <div title={skillsUserDir}>global: {skillsUserDir || '~/.agents/skills'}</div>
              <div title={skillsWorkspaceDir || undefined}>
                workspace: {skillsWorkspaceDir || (cwd ? `${cwd}/.agents/skills` : '— (sem workspace ativo)')}
              </div>
            </div>

            {/* Carregando */}
            {isLoadingSkills && skills.length === 0 && (
              <div
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  gap: 8,
                  padding: '30px 16px',
                  fontSize: 13,
                  color: 'var(--text-muted)'
                }}
              >
                <SpinnerIcon size={16} /> Carregando skills...
              </div>
            )}

            {/* Erro geral na consulta */}
            {skillsError && !isLoadingSkills && (
              <div
                style={{
                  padding: '16px',
                  borderRadius: 8,
                  backgroundColor: 'rgba(234, 67, 53, 0.1)',
                  color: 'var(--status-failed)',
                  fontSize: 13,
                  textAlign: 'center'
                }}
              >
                {skillsError}
              </div>
            )}

            {/* Estado vazio com instruções */}
            {!isLoadingSkills && !skillsError && skills.length === 0 && (
              <div
                style={{
                  padding: '24px 16px',
                  textAlign: 'center',
                  color: 'var(--text-muted)',
                  fontSize: 13,
                  backgroundColor: 'var(--bg-sidebar)',
                  borderRadius: 10,
                  border: '1px solid var(--border-subtle)',
                  lineHeight: 1.6
                }}
              >
                Nenhuma skill encontrada.
                <br />
                <span style={{ fontSize: 12 }}>
                  Crie <code style={{ fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>~/.agents/skills/&lt;slug&gt;/SKILL.md</code> com
                  frontmatter <code style={{ fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>name</code> e{' '}
                  <code style={{ fontFamily: 'var(--font-mono)', color: 'var(--text-secondary)' }}>description</code>.
                </span>
              </div>
            )}

            {/* Lista de skills */}
            {skills.length > 0 && (
              <div
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 8
                }}
              >
                {skills.map((skill) => (
                  <div
                    key={skill.slug}
                    title={skill.path}
                    style={{
                      padding: '10px 12px',
                      backgroundColor: 'var(--bg-sidebar)',
                      border: '1px solid var(--border-subtle)',
                      borderRadius: 10
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                      <span style={{ fontWeight: 600, fontSize: 13, color: 'var(--text-primary)' }}>{skill.name}</span>
                      <span
                        style={{
                          fontSize: 10,
                          fontFamily: 'var(--font-mono)',
                          padding: '2px 6px',
                          borderRadius: 4,
                          backgroundColor: 'var(--bg-pill)',
                          color: 'var(--text-muted)'
                        }}
                      >
                        /{skill.slug}
                      </span>
                      <span
                        style={{
                          fontSize: 10,
                          textTransform: 'uppercase',
                          fontWeight: 600,
                          padding: '2px 6px',
                          borderRadius: 4,
                          backgroundColor: 'var(--bg-pill)',
                          color: skill.scope === 'workspace' || skill.scope === 'managed' ? 'var(--accent-blue)' : 'var(--text-muted)'
                        }}
                      >
                        {skill.scope === 'workspace'
                          ? 'workspace'
                          : skill.scope === 'managed'
                            ? (skill.packName || skill.packSlug || 'pacote')
                            : 'global'}
                      </span>
                    </div>
                    {skill.description && (
                      <div
                        style={{
                          marginTop: 4,
                          fontSize: 12,
                          color: 'var(--text-secondary)',
                          lineHeight: 1.4,
                          display: '-webkit-box',
                          WebkitLineClamp: 2,
                          WebkitBoxOrient: 'vertical',
                          overflow: 'hidden'
                        }}
                      >
                        {skill.description}
                      </div>
                    )}
                    {skill.secrets && skill.secrets.length > 0 && (
                      <div
                        style={{
                          marginTop: 8,
                          paddingTop: 8,
                          borderTop: '1px solid var(--border-subtle)',
                          display: 'flex',
                          flexDirection: 'column',
                          gap: 6
                        }}
                      >
                        <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--text-secondary)' }}>
                          Credenciais no Vault (nunca enviadas ao modelo)
                        </div>
                        {skill.secrets.map((sec) => {
                          const vKey = `${skill.slug}:${sec.id}`
                          const draft = vaultDrafts[vKey] ?? ''
                          const busy = vaultBusyKey === vKey
                          return (
                            <div
                              key={sec.id}
                              style={{
                                display: 'flex',
                                alignItems: 'center',
                                gap: 6,
                                flexWrap: 'wrap'
                              }}
                            >
                              <span style={{ fontSize: 11.5, color: 'var(--text-primary)', minWidth: 110 }}>
                                {sec.label}{' '}
                                <code style={{ fontSize: 10, color: 'var(--text-muted)' }}>
                                  {`{{VAULT:${sec.id}}}`}
                                </code>
                              </span>
                              <span
                                style={{
                                  fontSize: 10,
                                  padding: '1px 6px',
                                  borderRadius: 4,
                                  fontWeight: 600,
                                  backgroundColor: sec.configured ? 'rgba(15, 157, 88, 0.12)' : 'rgba(249, 171, 0, 0.14)',
                                  color: sec.configured ? 'var(--status-completed)' : '#b06000'
                                }}
                              >
                                {sec.configured ? 'Configurado' : sec.required ? 'Pendente' : 'Opcional'}
                              </span>
                              {sec.allowedDomains && sec.allowedDomains.length > 0 && (
                                <span style={{ fontSize: 10, color: 'var(--text-muted)' }}>
                                  ({sec.allowedDomains.join(', ')})
                                </span>
                              )}
                              <input
                                type={sec.type === 'text' ? 'text' : 'password'}
                                value={draft}
                                placeholder={sec.configured ? '•••••• (digite para atualizar)' : 'Digite o valor...'}
                                onChange={(e) => setVaultDrafts((prev) => ({ ...prev, [vKey]: e.target.value }))}
                                style={{
                                  flex: 1,
                                  minWidth: 140,
                                  padding: '4px 8px',
                                  fontSize: 12,
                                  borderRadius: 6,
                                  border: '1px solid var(--border-card)',
                                  backgroundColor: 'var(--bg-card)',
                                  color: 'var(--text-primary)'
                                }}
                              />
                              <button
                                type="button"
                                disabled={busy || !draft}
                                onClick={() => handleSaveVaultSecret(skill.slug, sec.id)}
                                style={{
                                  padding: '4px 9px',
                                  borderRadius: 6,
                                  border: 'none',
                                  backgroundColor: draft ? 'var(--accent-blue)' : 'var(--bg-pill)',
                                  color: draft ? '#fff' : 'var(--text-muted)',
                                  fontSize: 11.5,
                                  fontWeight: 600,
                                  cursor: busy || !draft ? 'default' : 'pointer'
                                }}
                              >
                                {busy ? '...' : 'Salvar'}
                              </button>
                              {sec.configured && (
                                <button
                                  type="button"
                                  disabled={busy}
                                  onClick={() => handleDeleteVaultSecret(skill.slug, sec.id)}
                                  style={{
                                    padding: '4px 8px',
                                    borderRadius: 6,
                                    border: '1px solid var(--border-card)',
                                    backgroundColor: 'transparent',
                                    color: 'var(--status-failed)',
                                    fontSize: 11.5,
                                    cursor: busy ? 'wait' : 'pointer'
                                  }}
                                >
                                  Remover
                                </button>
                              )}
                            </div>
                          )
                        })}
                      </div>
                    )}
                  </div>
                ))}
              </div>
            )}

            {/* Dica de uso na conversa */}
            <div style={{ fontSize: 12, color: 'var(--text-muted)', lineHeight: 1.5, padding: '0 2px' }}>
              💡 Em uma conversa, digite <code style={{ fontFamily: 'var(--font-mono)' }}>/</code> ou{' '}
              <code style={{ fontFamily: 'var(--font-mono)' }}>$</code> no campo de prompt para inserir uma skill.
            </div>
          </div>
        )}

        {/* Conteúdo da Aba Prompts */}
        {activeTab === 'prompts' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            {/* Mensagem de erro se houver */}
            {promptsError && (
              <div
                style={{
                  padding: '8px 12px',
                  borderRadius: 8,
                  backgroundColor: 'rgba(239, 68, 68, 0.1)',
                  border: '1px solid var(--status-failed)',
                  color: 'var(--status-failed)',
                  fontSize: 13
                }}
              >
                {promptsError}
              </div>
            )}

            {/* Formulário de criação/edição no topo */}
            <form
              onSubmit={handleSavePrompt}
              style={{
                display: 'flex',
                flexDirection: 'column',
                gap: 8,
                padding: 12,
                borderRadius: 10,
                backgroundColor: 'var(--bg-sidebar)',
                border: '1px solid var(--border-subtle)'
              }}
            >
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                  {editingPromptId ? 'Editar Prompt' : 'Novo Prompt'}
                </span>
                {editingPromptId && (
                  <button
                    type="button"
                    onClick={handleCancelEdit}
                    style={{
                      fontSize: 12,
                      color: 'var(--text-muted)',
                      border: 'none',
                      background: 'none',
                      cursor: 'pointer'
                    }}
                  >
                    Cancelar edição
                  </button>
                )}
              </div>

              <input
                type="text"
                placeholder="Título do prompt (ex: Revisão de código)"
                value={formTitle}
                onChange={(e) => setFormTitle(e.target.value)}
                style={{
                  padding: '7px 10px',
                  borderRadius: 6,
                  backgroundColor: 'var(--bg-modal)',
                  border: '1px solid var(--border-card)',
                  color: 'var(--text-primary)',
                  fontSize: 13,
                  outline: 'none'
                }}
              />

              <textarea
                placeholder="Conteúdo do prompt..."
                value={formContent}
                onChange={(e) => setFormContent(e.target.value)}
                rows={3}
                style={{
                  padding: '7px 10px',
                  borderRadius: 6,
                  backgroundColor: 'var(--bg-modal)',
                  border: '1px solid var(--border-card)',
                  color: 'var(--text-primary)',
                  fontSize: 13,
                  resize: 'vertical',
                  outline: 'none',
                  fontFamily: 'inherit'
                }}
              />

              <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 6, marginTop: 2 }}>
                <button
                  type="submit"
                  disabled={isSavingPrompt || !formTitle.trim() || !formContent.trim()}
                  style={{
                    padding: '6px 14px',
                    borderRadius: 6,
                    backgroundColor: 'var(--accent-blue)',
                    color: '#ffffff',
                    fontSize: 12,
                    fontWeight: 500,
                    border: 'none',
                    cursor: isSavingPrompt || !formTitle.trim() || !formContent.trim() ? 'not-allowed' : 'pointer',
                    opacity: isSavingPrompt || !formTitle.trim() || !formContent.trim() ? 0.6 : 1
                  }}
                >
                  {isSavingPrompt ? 'Salvando...' : editingPromptId ? 'Salvar Alterações' : 'Salvar Prompt'}
                </button>
              </div>
            </form>

            {/* Cabeçalho da Lista */}
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginTop: 4 }}>
              <span style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                Prompts Salvos ({savedPrompts.length})
              </span>
              <button
                type="button"
                onClick={loadSavedPrompts}
                disabled={isLoadingPrompts}
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 4,
                  fontSize: 12,
                  color: 'var(--text-muted)',
                  border: 'none',
                  background: 'none',
                  cursor: 'pointer'
                }}
              >
                <RefreshIcon size={12} />
                <span>Atualizar</span>
              </button>
            </div>

            {/* Lista de Prompts */}
            {isLoadingPrompts && savedPrompts.length === 0 ? (
              <div style={{ display: 'flex', alignItems: 'center', gap: 8, padding: 16, color: 'var(--text-muted)', fontSize: 13 }}>
                <SpinnerIcon size={14} /> Carregando prompts salvos...
              </div>
            ) : savedPrompts.length === 0 ? (
              <div style={{ padding: '24px 12px', textAlign: 'center', color: 'var(--text-muted)', fontSize: 13 }}>
                Nenhum prompt salvo ainda. Crie um acima para reutilizar com o gatilho <code style={{ fontFamily: 'var(--font-mono)' }}>@</code>!
              </div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                {savedPrompts.map((p) => {
                  const singleLinePreview = p.content.replace(/[\r\n]+/g, ' ').trim()
                  const isConfirmingDelete = deletingPromptId === p.id

                  return (
                    <div
                      key={p.id}
                      style={{
                        padding: '10px 12px',
                        borderRadius: 8,
                        backgroundColor: 'var(--bg-sidebar)',
                        border: '1px solid var(--border-subtle)',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 12
                      }}
                    >
                      <div style={{ minWidth: 0, flex: 1 }}>
                        <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis', display: 'flex', alignItems: 'center', gap: 6 }}>
                          <span>{p.title}</span>
                          {p.scope === 'dev' && (
                            <span style={{ fontSize: 10, padding: '1px 5px', borderRadius: 4, backgroundColor: 'rgba(59, 130, 246, 0.2)', color: 'var(--accent-blue)', fontWeight: 700 }}>
                              DEV
                            </span>
                          )}
                        </div>
                        <div
                          style={{
                            marginTop: 3,
                            fontSize: 12,
                            color: 'var(--text-secondary)',
                            whiteSpace: 'nowrap',
                            overflow: 'hidden',
                            textOverflow: 'ellipsis'
                          }}
                          title={p.content}
                        >
                          {singleLinePreview}
                        </div>
                      </div>

                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                        <button
                          type="button"
                          onClick={() => handleStartEdit(p)}
                          style={{
                            padding: '4px 8px',
                            fontSize: 12,
                            borderRadius: 6,
                            border: '1px solid var(--border-card)',
                            backgroundColor: 'transparent',
                            color: 'var(--text-secondary)',
                            cursor: 'pointer'
                          }}
                        >
                          Editar
                        </button>
                        <button
                          type="button"
                          onClick={() => handleDeletePrompt(p.id)}
                          style={{
                            padding: '4px 8px',
                            fontSize: 12,
                            borderRadius: 6,
                            border: isConfirmingDelete ? '1px solid var(--status-failed)' : '1px solid var(--border-card)',
                            backgroundColor: isConfirmingDelete ? 'rgba(239, 68, 68, 0.15)' : 'transparent',
                            color: isConfirmingDelete ? 'var(--status-failed)' : 'var(--text-muted)',
                            fontWeight: isConfirmingDelete ? 600 : 400,
                            cursor: 'pointer',
                            transition: 'all 0.15s'
                          }}
                        >
                          {isConfirmingDelete ? 'Confirmar?' : 'Excluir'}
                        </button>
                      </div>
                    </div>
                  )
                })}
              </div>
            )}

            {/* Dica de uso na conversa */}
            <div style={{ fontSize: 12, color: 'var(--text-muted)', lineHeight: 1.5, padding: '0 2px' }}>
              💡 Em uma conversa, digite <code style={{ fontFamily: 'var(--font-mono)' }}>@</code> no campo de mensagem para inserir um prompt salvo.
            </div>
          </div>
        )}

        {/* Conteúdo da Aba Automações (Tarefas Agendadas) */}
        {activeTab === 'schedules' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <SchedulesTab
              defaultCwd={cwd || ''}
              onOpenConversation={(convId) => {
                onClose()
                onSelectConversation?.(convId)
              }}
            />
          </div>
        )}

        {/* Conteúdo da Aba Bot Remoto (Telegram) */}
        {activeTab === 'telegram' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <TelegramBotTab defaultCwd={cwd || ''} />
          </div>
        )}

        {/* Conteúdo da Aba Navegador (Browser Bridge) */}
        {activeTab === 'browser' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <BrowserSetupWizard isEmbeddedInModal={true} />
          </div>
        )}

        {/* Conteúdo da Aba Desenvolvedor */}
        {activeTab === 'developer' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
            {/* Seção 1: Diagnóstico em 1 Clique */}
            <div style={{ padding: '14px 16px', borderRadius: 8, backgroundColor: 'var(--bg-sidebar)', border: '1px solid var(--border-subtle)', display: 'flex', flexDirection: 'column', gap: 10 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                  Diagnóstico do Sistema
                </span>
                <button
                  type="button"
                  onClick={handleCopyReport}
                  disabled={isLoadingDiagnostics}
                  style={{
                    padding: '6px 14px',
                    borderRadius: 8,
                    backgroundColor: copiedReport ? 'var(--status-completed)' : 'var(--bg-pill)',
                    border: '1px solid var(--border-card)',
                    color: copiedReport ? '#ffffff' : 'var(--text-primary)',
                    fontSize: 12,
                    fontWeight: 600,
                    cursor: 'pointer',
                    transition: 'all 0.15s'
                  }}
                >
                  {copiedReport ? '✓ Copiado!' : '📋 Copiar Relatório'}
                </button>
              </div>

              {diagnosticsInfo ? (
                <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8, fontSize: 12 }}>
                  <div style={{ color: 'var(--text-muted)' }}>Versão do App: <strong style={{ color: 'var(--text-primary)' }}>{diagnosticsInfo.appVersion || '0.4.1'}</strong></div>
                  <div style={{ color: 'var(--text-muted)' }}>Ambiente: <strong style={{ color: 'var(--text-primary)' }}>{diagnosticsInfo.os}/{diagnosticsInfo.arch}</strong></div>
                  <div style={{ color: 'var(--text-muted)' }}>Agente ACP: <strong style={{ color: diagnosticsInfo.agentAlive ? 'var(--status-completed)' : 'var(--status-failed)' }}>{diagnosticsInfo.agentAlive ? 'Ativo' : 'Inativo'} ({diagnosticsInfo.agentBinary})</strong></div>
                  <div style={{ color: 'var(--text-muted)' }}>Banco SQLite: <strong style={{ color: diagnosticsInfo.dbOk ? 'var(--status-completed)' : 'var(--status-failed)' }}>{diagnosticsInfo.dbOk ? 'OK' : 'Falha'}</strong></div>
                </div>
              ) : (
                <div style={{ fontSize: 12, color: 'var(--text-muted)' }}>
                  {isLoadingDiagnostics ? 'Carregando diagnósticos...' : 'Nenhum dado disponível.'}
                </div>
              )}
            </div>

            {/* Seção 2: Canal do Updater */}
            <div style={{ padding: '14px 16px', borderRadius: 8, backgroundColor: 'var(--bg-sidebar)', border: '1px solid var(--border-subtle)', display: 'flex', flexDirection: 'column', gap: 10 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <div>
                  <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                    Canal de Atualizações
                  </div>
                  <div style={{ fontSize: 12, color: 'var(--text-muted)', marginTop: 2 }}>
                    Canal de distribuição para busca de novas versões do aplicativo.
                  </div>
                </div>
                <div style={{ display: 'flex', gap: 6 }}>
                  <button
                    type="button"
                    onClick={() => handleChangeChannel('stable')}
                    disabled={isSavingDevConfig}
                    style={{
                      padding: '5px 12px',
                      borderRadius: 6,
                      fontSize: 12,
                      fontWeight: updateChannel === 'stable' ? 600 : 400,
                      backgroundColor: updateChannel === 'stable' ? 'var(--accent-blue)' : 'var(--bg-pill)',
                      border: '1px solid ' + (updateChannel === 'stable' ? 'var(--accent-blue)' : 'var(--border-card)'),
                      color: updateChannel === 'stable' ? '#ffffff' : 'var(--text-primary)',
                      cursor: 'pointer'
                    }}
                  >
                    Estável
                  </button>
                  <button
                    type="button"
                    onClick={() => handleChangeChannel('dev')}
                    disabled={isSavingDevConfig}
                    style={{
                      padding: '5px 12px',
                      borderRadius: 6,
                      fontSize: 12,
                      fontWeight: updateChannel === 'dev' ? 600 : 400,
                      backgroundColor: updateChannel === 'dev' ? 'var(--accent-blue)' : 'var(--bg-pill)',
                      border: '1px solid ' + (updateChannel === 'dev' ? 'var(--accent-blue)' : 'var(--border-card)'),
                      color: updateChannel === 'dev' ? '#ffffff' : 'var(--text-primary)',
                      cursor: 'pointer'
                    }}
                  >
                    Dev (Pré-release)
                  </button>
                </div>
              </div>

              {/* Verificação automática de atualizações */}
              <label
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 10,
                  padding: '10px 12px',
                  borderRadius: 10,
                  border: '1px solid var(--border-card)',
                  backgroundColor: 'var(--bg-card)',
                  cursor: savingAutoUpdateCheck ? 'wait' : 'pointer'
                }}
              >
                <input
                  type="checkbox"
                  checked={autoUpdateCheck}
                  disabled={savingAutoUpdateCheck}
                  onChange={async (e) => {
                    const next = e.target.checked
                    setSavingAutoUpdateCheck(true)
                    try {
                      await updateRuntimeConfig({ autoUpdateCheck: next })
                      setAutoUpdateCheck(next)
                    } catch (err) {
                      setToastError(err instanceof Error ? err.message : 'Falha ao salvar')
                    } finally {
                      setSavingAutoUpdateCheck(false)
                    }
                  }}
                  style={{
                    width: 16,
                    height: 16,
                    accentColor: 'var(--accent-blue)',
                    cursor: 'inherit',
                    flexShrink: 0
                  }}
                />
                <div style={{ display: 'flex', flexDirection: 'column', gap: 2, minWidth: 0 }}>
                  <span style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--text-primary)' }}>
                    Verificar atualizações automaticamente
                  </span>
                  <span style={{ fontSize: 11, color: 'var(--text-muted)', lineHeight: 1.4 }}>
                    Consulta novas versões em segundo plano (a cada 4 horas e ao focar a janela) e
                    avisa quando o download terminar.
                  </span>
                </div>
              </label>

              <div style={{ display: 'flex', alignItems: 'center', gap: 10, marginTop: 12, flexWrap: 'wrap' }}>
                <button
                  type="button"
                  onClick={async () => {
                    setCheckingUpdate(true)
                    setUpdateFeedback(null)
                    try {
                      const res = await checkUpdaterNow()
                      if (res?.status === 'ready' && res.update) {
                        setUpdateFeedback(`Versão ${res.update.version} pronta para instalação!`)
                      } else if (res?.status === 'downloading') {
                        setUpdateFeedback(`Baixando versão ${res.update?.version || ''}...`)
                      } else if (res?.error) {
                        setUpdateFeedback(`Erro: ${res.error}`)
                      } else {
                        setUpdateFeedback('Aplicativo já está na versão mais recente.')
                      }
                    } catch {
                      setUpdateFeedback('Falha ao verificar atualizações.')
                    } finally {
                      setCheckingUpdate(false)
                    }
                  }}
                  disabled={checkingUpdate}
                  style={{
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 6,
                    padding: '6px 14px',
                    borderRadius: 6,
                    fontSize: 12,
                    fontWeight: 500,
                    backgroundColor: 'var(--bg-pill)',
                    border: '1px solid var(--border-card)',
                    color: 'var(--text-primary)',
                    cursor: checkingUpdate ? 'wait' : 'pointer'
                  }}
                >
                  <RefreshIcon size={12} className={checkingUpdate ? 'animate-spin' : ''} />
                  {checkingUpdate ? 'Verificando...' : 'Verificar atualizações agora'}
                </button>

                <button
                  type="button"
                  onClick={async () => {
                    setRevealingLogs(true)
                    await revealLogsFolder()
                    setRevealingLogs(false)
                  }}
                  disabled={revealingLogs}
                  style={{
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 6,
                    padding: '6px 14px',
                    borderRadius: 6,
                    fontSize: 12,
                    fontWeight: 500,
                    backgroundColor: 'transparent',
                    border: '1px solid var(--border-card)',
                    color: 'var(--text-secondary)',
                    cursor: revealingLogs ? 'wait' : 'pointer'
                  }}
                >
                  📁 Abrir pasta de logs
                </button>

                {updateFeedback && (
                  <span style={{ fontSize: 12, color: 'var(--accent-blue)', fontWeight: 500 }}>
                    {updateFeedback}
                  </span>
                )}
              </div>
            </div>

            {/* Seção: Arquivos modificados + diff + abrir no VS Code */}
            <div style={{ padding: '14px 16px', borderRadius: 8, backgroundColor: 'var(--bg-sidebar)', border: '1px solid var(--border-subtle)', display: 'flex', flexDirection: 'column', gap: 10 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
                <div>
                  <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                    Arquivos Modificados
                  </div>
                  <div style={{ fontSize: 11, color: 'var(--text-muted)', marginTop: 2, fontFamily: 'var(--font-mono)' }}>
                    {cwd || 'Workspace padrão'}
                  </div>
                </div>
                <div style={{ display: 'flex', gap: 6 }}>
                  <button
                    type="button"
                    onClick={() => cwd && handleOpenInEditor(cwd)}
                    disabled={!cwd}
                    title="Abrir a pasta do workspace no VS Code"
                    style={{
                      padding: '5px 12px',
                      borderRadius: 6,
                      backgroundColor: 'var(--bg-pill)',
                      border: '1px solid var(--border-card)',
                      color: 'var(--text-primary)',
                      fontSize: 12,
                      fontWeight: 500,
                      cursor: cwd ? 'pointer' : 'not-allowed',
                      opacity: cwd ? 1 : 0.6
                    }}
                  >
                    Abrir pasta no VS Code
                  </button>
                  <button
                    type="button"
                    onClick={() => void loadChangedFiles()}
                    disabled={isLoadingChangedFiles}
                    title="Atualizar lista"
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 5,
                      padding: '5px 12px',
                      borderRadius: 6,
                      backgroundColor: 'var(--bg-pill)',
                      border: '1px solid var(--border-card)',
                      color: 'var(--text-primary)',
                      fontSize: 12,
                      fontWeight: 500,
                      cursor: isLoadingChangedFiles ? 'wait' : 'pointer'
                    }}
                  >
                    {isLoadingChangedFiles ? <SpinnerIcon size={12} /> : <RefreshIcon size={12} />}
                    Atualizar
                  </button>
                </div>
              </div>

              {editorError && (
                <div style={{ fontSize: 12, color: 'var(--status-failed)', lineHeight: 1.4 }}>{editorError}</div>
              )}

              {changedFilesError && (
                <div style={{ fontSize: 12, color: 'var(--status-failed)' }}>{changedFilesError}</div>
              )}

              {!isLoadingChangedFiles && !changedFilesAvailable && (
                <div style={{ fontSize: 12, color: 'var(--text-muted)', lineHeight: 1.4 }}>
                  {changedFilesReason || 'Não foi possível listar arquivos modificados.'}
                </div>
              )}

              {changedFilesAvailable && !isLoadingChangedFiles && changedFiles.length === 0 && !changedFilesError && (
                <div style={{ fontSize: 12, color: 'var(--text-muted)' }}>
                  Nenhum arquivo modificado no workspace.
                </div>
              )}

              {changedFiles.length > 0 && (
                <div style={{ display: 'flex', gap: 14, minHeight: 0 }}>
                  {/* Lista de arquivos */}
                  <div style={{ width: 260, flexShrink: 0, maxHeight: 460, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 2 }}>
                    {changedFiles.map((f) => {
                      const active = selectedFile === f.path
                      return (
                        <button
                          key={f.path}
                          type="button"
                          onClick={() => setSelectedFile(f.path)}
                          title={f.path}
                          style={{
                            display: 'flex',
                            alignItems: 'center',
                            gap: 6,
                            padding: '5px 8px',
                            borderRadius: 6,
                            textAlign: 'left',
                            backgroundColor: active ? 'var(--bg-pill-hover)' : 'transparent',
                            border: 'none',
                            cursor: 'pointer',
                            minWidth: 0
                          }}
                        >
                          <span
                            style={{
                              fontFamily: 'var(--font-mono)',
                              fontSize: 10,
                              fontWeight: 700,
                              color: statusColor(f.status),
                              flexShrink: 0
                            }}
                          >
                            {f.status || '·'}
                          </span>
                          <span
                            style={{
                              fontSize: 12,
                              color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                              overflow: 'hidden',
                              textOverflow: 'ellipsis',
                              whiteSpace: 'nowrap'
                            }}
                          >
                            {f.path}
                          </span>
                        </button>
                      )
                    })}
                  </div>

                  {/* Diff do arquivo selecionado */}
                  <div style={{ flex: 1, minWidth: 0 }}>
                    {selectedFile && (
                      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, marginBottom: 6 }}>
                        <span
                          style={{
                            fontSize: 11,
                            fontFamily: 'var(--font-mono)',
                            color: 'var(--text-muted)',
                            overflow: 'hidden',
                            textOverflow: 'ellipsis',
                            whiteSpace: 'nowrap'
                          }}
                          title={selectedFile}
                        >
                          {selectedFile}
                        </span>
                        <button
                          type="button"
                          onClick={() => handleOpenInEditor(`${cwd}/${selectedFile}`.replace(/\\/g, '/'))}
                          style={{
                            padding: '3px 10px',
                            borderRadius: 6,
                            backgroundColor: 'transparent',
                            border: '1px solid var(--border-card)',
                            color: 'var(--accent-blue)',
                            fontSize: 11,
                            fontWeight: 600,
                            cursor: 'pointer',
                            flexShrink: 0
                          }}
                        >
                          Abrir no VS Code
                        </button>
                      </div>
                    )}
                    {isLoadingDiff ? (
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 12, color: 'var(--text-muted)' }}>
                        <SpinnerIcon size={14} /> Carregando diff...
                      </div>
                    ) : fileDiff ? (
                      <DiffViewer
                        oldString={fileDiff.oldText}
                        newString={fileDiff.newText}
                        filePath={selectedFile || undefined}
                        maxHeight={460}
                      />
                    ) : (
                      <div style={{ fontSize: 12, color: 'var(--text-muted)' }}>Selecione um arquivo.</div>
                    )}
                  </div>
                </div>
              )}
            </div>

            {/* Seção 3: Editor de GEMINI.md / AGENTS.md */}
            <div style={{ padding: '14px 16px', borderRadius: 8, backgroundColor: 'var(--bg-sidebar)', border: '1px solid var(--border-subtle)', display: 'flex', flexDirection: 'column', gap: 10 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
                <div>
                  <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                    Instruções do Workspace Ativo
                  </div>
                  <div style={{ fontSize: 11, color: 'var(--text-muted)', marginTop: 2, fontFamily: 'var(--font-mono)' }}>
                    {cwd || 'Workspace padrão'} {instructionFile?.exists ? '• (carregado do disco)' : '• (novo arquivo)'}
                  </div>
                </div>
                <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
                  <button
                    type="button"
                    onClick={() => setSelectedInstructionName('GEMINI.md')}
                    style={{
                      padding: '4px 10px',
                      borderRadius: 6,
                      fontSize: 12,
                      fontWeight: selectedInstructionName === 'GEMINI.md' ? 600 : 400,
                      backgroundColor: selectedInstructionName === 'GEMINI.md' ? 'var(--bg-pill-hover)' : 'transparent',
                      border: '1px solid ' + (selectedInstructionName === 'GEMINI.md' ? 'var(--border-card)' : 'transparent'),
                      color: selectedInstructionName === 'GEMINI.md' ? 'var(--text-primary)' : 'var(--text-muted)',
                      cursor: 'pointer'
                    }}
                  >
                    GEMINI.md
                  </button>
                  <button
                    type="button"
                    onClick={() => setSelectedInstructionName('AGENTS.md')}
                    style={{
                      padding: '4px 10px',
                      borderRadius: 6,
                      fontSize: 12,
                      fontWeight: selectedInstructionName === 'AGENTS.md' ? 600 : 400,
                      backgroundColor: selectedInstructionName === 'AGENTS.md' ? 'var(--bg-pill-hover)' : 'transparent',
                      border: '1px solid ' + (selectedInstructionName === 'AGENTS.md' ? 'var(--border-card)' : 'transparent'),
                      color: selectedInstructionName === 'AGENTS.md' ? 'var(--text-primary)' : 'var(--text-muted)',
                      cursor: 'pointer'
                    }}
                  >
                    AGENTS.md
                  </button>
                  <button
                    type="button"
                    onClick={handleSaveInstruction}
                    disabled={isSavingInstruction || !cwd}
                    style={{
                      padding: '5px 12px',
                      borderRadius: 6,
                      backgroundColor: 'var(--accent-blue)',
                      border: 'none',
                      color: '#ffffff',
                      fontSize: 12,
                      fontWeight: 600,
                      cursor: cwd ? 'pointer' : 'not-allowed',
                      opacity: cwd ? 1 : 0.6
                    }}
                  >
                    {isSavingInstruction ? 'Salvando...' : '💾 Salvar'}
                  </button>
                </div>
              </div>

              {instructionToast && (
                <div style={{ fontSize: 12, padding: '6px 10px', borderRadius: 6, backgroundColor: 'rgba(52, 168, 83, 0.15)', color: 'var(--status-completed)' }}>
                  {instructionToast}
                </div>
              )}

              {isLoadingInstruction ? (
                <div style={{ fontSize: 12, color: 'var(--text-muted)', padding: 20, textAlign: 'center' }}>
                  Carregando arquivo de instruções...
                </div>
              ) : (
                <textarea
                  value={instructionContent}
                  onChange={(e) => setInstructionContent(e.target.value)}
                  placeholder={`Insira diretrizes e regras em Markdown para ${selectedInstructionName}...`}
                  style={{
                    width: '100%',
                    height: 280,
                    padding: 12,
                    borderRadius: 8,
                    border: '1px solid var(--border-subtle)',
                    backgroundColor: 'var(--bg-code)',
                    color: 'var(--text-primary)',
                    fontFamily: 'var(--font-mono)',
                    fontSize: 12.5,
                    lineHeight: 1.5,
                    resize: 'vertical'
                  }}
                />
              )}
            </div>
          </div>
        )}
          </div>
        </div>
      </section>
    </div>
  )
}
