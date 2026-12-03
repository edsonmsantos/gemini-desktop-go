import React, { useState, useEffect, useCallback } from 'react'
import { CloseIcon, ClockIcon, GlobeIcon, RefreshIcon, SendIcon, SpinnerIcon } from './icons'
import { ChangedFile, DiagnosticsInfo, MCPServer, SavedPrompt, SettingsTab, Skill, WorkspaceInstructionFile } from '../types'
import {
  fetchMCPServers,
  fetchSkills,
  toggleMCPServer,
  fetchSavedPrompts,
  createSavedPrompt,
  updateSavedPrompt,
  deleteSavedPrompt,
  getRuntimeConfig,
  updateRuntimeConfig,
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
  onSelectConversation
}) => {
  const [activeTab, setActiveTab] = useState<SettingsTab>(initialTab)

  useEffect(() => {
    if (isOpen) {
      setActiveTab(initialTab)
    }
  }, [isOpen, initialTab])

  // Estado do Modo Desenvolvedor
  const [isDeveloperMode, setIsDeveloperMode] = useState<boolean>(false)
  const [updateChannel, setUpdateChannel] = useState<string>('stable')
  const [isSavingDevConfig, setIsSavingDevConfig] = useState<boolean>(false)
  const [checkingUpdate, setCheckingUpdate] = useState<boolean>(false)
  const [updateFeedback, setUpdateFeedback] = useState<string | null>(null)
  const [revealingLogs, setRevealingLogs] = useState<boolean>(false)

  // Tipo de execução padrão ("ask" pergunta sempre | "full" acesso completo | "total" acesso total)
  const [executionMode, setExecutionMode] = useState<'ask' | 'full' | 'total'>('ask')
  const [isSavingExecutionMode, setIsSavingExecutionMode] = useState<boolean>(false)
  const [exportingBulk, setExportingBulk] = useState<boolean>(false)
  const [exportBulkFeedback, setExportBulkFeedback] = useState<string | null>(null)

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
      setUpdateChannel(cfg.updateChannel || 'stable')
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
    }
  }, [isOpen, loadDevConfig])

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
      setSkillsUserDir(res.userDir ?? '')
      setSkillsWorkspaceDir(res.workspaceDir ?? null)
    } catch (err: unknown) {
      setSkillsError(err instanceof Error ? err.message : 'Falha ao consultar skills')
    } finally {
      setIsLoadingSkills(false)
    }
  }, [cwd])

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

  return (
    <div
      style={{
        position: 'fixed',
        inset: 0,
        backgroundColor: 'rgba(0, 0, 0, 0.65)',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        zIndex: 9999,
        backdropFilter: 'blur(3px)'
      }}
      onClick={onClose}
    >
      <div
        style={{
          width: activeTab === 'schedules' || activeTab === 'telegram' ? 720 : activeTab === 'mcp' || activeTab === 'prompts' || activeTab === 'browser' || activeTab === 'developer' ? 640 : 480,
          maxWidth: '92vw',
          maxHeight: '85vh',
          backgroundColor: 'var(--bg-modal)',
          borderRadius: 16,
          border: '1px solid var(--border-card)',
          boxShadow: '0 16px 40px rgba(0,0,0,0.5)',
          padding: 24,
          display: 'flex',
          flexDirection: 'column',
          gap: 16,
          overflow: 'hidden'
        }}
        onClick={(e) => e.stopPropagation()}
      >
        {/* Cabeçalho do Modal */}
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
          <h2 style={{ fontSize: 18, fontWeight: 500, color: 'var(--text-primary)' }}>Configurações</h2>
          <button
            type="button"
            onClick={onClose}
            style={{
              padding: 6,
              borderRadius: '50%',
              color: 'var(--text-secondary)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center'
            }}
          >
            <CloseIcon size={18} />
          </button>
        </div>

        {/* Abas */}
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, borderBottom: '1px solid var(--border-subtle)', paddingBottom: 6 }}>
          <button
            type="button"
            onClick={() => setActiveTab('general')}
            style={{
              padding: '6px 14px',
              borderRadius: 14,
              fontSize: 13,
              fontWeight: 500,
              backgroundColor: activeTab === 'general' ? 'var(--bg-pill-hover)' : 'transparent',
              color: activeTab === 'general' ? 'var(--text-primary)' : 'var(--text-muted)',
              border: 'none',
              cursor: 'pointer',
              transition: 'background 0.15s, color 0.15s'
            }}
          >
            Geral
          </button>
          <button
            type="button"
            onClick={() => setActiveTab('mcp')}
            style={{
              padding: '6px 14px',
              borderRadius: 14,
              fontSize: 13,
              fontWeight: 500,
              backgroundColor: activeTab === 'mcp' ? 'var(--bg-pill-hover)' : 'transparent',
              color: activeTab === 'mcp' ? 'var(--text-primary)' : 'var(--text-muted)',
              border: 'none',
              cursor: 'pointer',
              display: 'flex',
              alignItems: 'center',
              gap: 6,
              transition: 'background 0.15s, color 0.15s'
            }}
          >
            <span>MCP Servers</span>
            {mcpServers.length > 0 && (
              <span
                style={{
                  fontSize: 11,
                  padding: '1px 6px',
                  borderRadius: 10,
                  backgroundColor: 'var(--bg-pill)',
                  color: 'var(--text-secondary)'
                }}
              >
                {activeCount}
              </span>
            )}
          </button>
          <button
            type="button"
            onClick={() => setActiveTab('skills')}
            style={{
              padding: '6px 14px',
              borderRadius: 14,
              fontSize: 13,
              fontWeight: 500,
              backgroundColor: activeTab === 'skills' ? 'var(--bg-pill-hover)' : 'transparent',
              color: activeTab === 'skills' ? 'var(--text-primary)' : 'var(--text-muted)',
              border: 'none',
              cursor: 'pointer',
              display: 'flex',
              alignItems: 'center',
              gap: 6,
              transition: 'background 0.15s, color 0.15s'
            }}
          >
            <span>Skills</span>
            {skills.length > 0 && (
              <span
                style={{
                  fontSize: 11,
                  padding: '1px 6px',
                  borderRadius: 10,
                  backgroundColor: 'var(--bg-pill)',
                  color: 'var(--text-secondary)'
                }}
              >
                {skills.length}
              </span>
            )}
          </button>
          <button
            type="button"
            onClick={() => setActiveTab('prompts')}
            style={{
              padding: '6px 14px',
              borderRadius: 14,
              fontSize: 13,
              fontWeight: 500,
              backgroundColor: activeTab === 'prompts' ? 'var(--bg-pill-hover)' : 'transparent',
              color: activeTab === 'prompts' ? 'var(--text-primary)' : 'var(--text-muted)',
              border: 'none',
              cursor: 'pointer',
              display: 'flex',
              alignItems: 'center',
              gap: 6,
              transition: 'background 0.15s, color 0.15s'
            }}
          >
            <span>Prompts</span>
            {savedPrompts.length > 0 && (
              <span
                style={{
                  fontSize: 11,
                  padding: '1px 6px',
                  borderRadius: 10,
                  backgroundColor: 'var(--bg-pill)',
                  color: 'var(--text-secondary)'
                }}
              >
                {savedPrompts.length}
              </span>
            )}
          </button>
          <button
            type="button"
            onClick={() => setActiveTab('schedules')}
            style={{
              padding: '6px 14px',
              borderRadius: 14,
              fontSize: 13,
              fontWeight: 500,
              backgroundColor: activeTab === 'schedules' ? 'var(--bg-pill-hover)' : 'transparent',
              color: activeTab === 'schedules' ? 'var(--text-primary)' : 'var(--text-muted)',
              border: 'none',
              cursor: 'pointer',
              display: 'flex',
              alignItems: 'center',
              gap: 6,
              transition: 'background 0.15s, color 0.15s'
            }}
          >
            <ClockIcon size={14} />
            <span>Automações</span>
          </button>
          <button
            type="button"
            onClick={() => setActiveTab('telegram')}
            style={{
              padding: '6px 14px',
              borderRadius: 14,
              fontSize: 13,
              fontWeight: 500,
              backgroundColor: activeTab === 'telegram' ? 'var(--bg-pill-hover)' : 'transparent',
              color: activeTab === 'telegram' ? 'var(--text-primary)' : 'var(--text-muted)',
              border: 'none',
              cursor: 'pointer',
              display: 'flex',
              alignItems: 'center',
              gap: 6,
              transition: 'background 0.15s, color 0.15s'
            }}
          >
            <SendIcon size={14} />
            <span>Bot Telegram</span>
          </button>
          <button
            type="button"
            onClick={() => setActiveTab('browser')}
            style={{
              padding: '6px 14px',
              borderRadius: 14,
              fontSize: 13,
              fontWeight: 500,
              backgroundColor: activeTab === 'browser' ? 'var(--bg-pill-hover)' : 'transparent',
              color: activeTab === 'browser' ? 'var(--text-primary)' : 'var(--text-muted)',
              border: 'none',
              cursor: 'pointer',
              display: 'flex',
              alignItems: 'center',
              gap: 6,
              transition: 'background 0.15s, color 0.15s'
            }}
          >
            <GlobeIcon size={14} />
            <span>Navegador</span>
          </button>
          {isDeveloperMode && (
            <button
              type="button"
              onClick={() => setActiveTab('developer')}
              style={{
                padding: '6px 14px',
                borderRadius: 14,
                fontSize: 13,
                fontWeight: 600,
                backgroundColor: activeTab === 'developer' ? 'var(--bg-pill-hover)' : 'transparent',
                color: activeTab === 'developer' ? 'var(--accent-blue)' : 'var(--text-muted)',
                border: 'none',
                cursor: 'pointer',
                display: 'flex',
                alignItems: 'center',
                gap: 6,
                transition: 'background 0.15s, color 0.15s'
              }}
            >
              <span>Desenvolvedor</span>
              <span
                style={{
                  fontSize: 10,
                  padding: '1px 5px',
                  borderRadius: 4,
                  backgroundColor: 'rgba(59, 130, 246, 0.2)',
                  color: 'var(--accent-blue)',
                  fontWeight: 700
                }}
              >
                DEV
              </span>
            </button>
          )}
        </div>

        {/* Conteúdo da Aba Geral */}
        {activeTab === 'general' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14, overflowY: 'auto' }}>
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
                  gap: 6,
                  overflowY: 'auto',
                  maxHeight: 320,
                  paddingRight: 4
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
            {/* Header da seção Skills: contador e botão refresh */}
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <span style={{ fontSize: 13, fontWeight: 500, color: 'var(--text-secondary)' }}>
                {skills.length} skill{skills.length === 1 ? '' : 's'} disponíve{skills.length === 1 ? 'l' : 'is'}
              </span>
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
                  gap: 6,
                  overflowY: 'auto',
                  maxHeight: 320,
                  paddingRight: 4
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
                          color: skill.scope === 'workspace' ? 'var(--accent-blue)' : 'var(--text-muted)'
                        }}
                      >
                        {skill.scope === 'workspace' ? 'workspace' : 'global'}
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
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14, overflowY: 'auto', maxHeight: '60vh' }}>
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
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14, overflowY: 'auto', maxHeight: '65vh', paddingRight: 4 }}>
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
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14, overflowY: 'auto', maxHeight: '65vh', paddingRight: 4 }}>
            <TelegramBotTab defaultCwd={cwd || ''} />
          </div>
        )}

        {/* Conteúdo da Aba Navegador (Browser Bridge) */}
        {activeTab === 'browser' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14, overflowY: 'auto', maxHeight: '65vh', paddingRight: 4 }}>
            <BrowserSetupWizard isEmbeddedInModal={true} />
          </div>
        )}

        {/* Conteúdo da Aba Desenvolvedor */}
        {activeTab === 'developer' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 16, overflowY: 'auto', maxHeight: '65vh', paddingRight: 4 }}>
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
                <div style={{ display: 'flex', gap: 12, minHeight: 0 }}>
                  {/* Lista de arquivos */}
                  <div style={{ width: 220, flexShrink: 0, maxHeight: 260, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 2 }}>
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
                        maxHeight={220}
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
                    height: 160,
                    padding: 10,
                    borderRadius: 8,
                    border: '1px solid var(--border-subtle)',
                    backgroundColor: 'var(--bg-code)',
                    color: 'var(--text-primary)',
                    fontFamily: 'var(--font-mono)',
                    fontSize: 12,
                    lineHeight: 1.5,
                    resize: 'vertical'
                  }}
                />
              )}
            </div>
          </div>
        )}

        {/* Rodapé do Modal */}
        <div style={{ display: 'flex', justifyContent: 'flex-end', marginTop: 4 }}>
          <button
            type="button"
            onClick={onClose}
            style={{
              padding: '8px 20px',
              borderRadius: 20,
              backgroundColor: 'var(--accent-blue)',
              color: '#ffffff',
              fontSize: 14,
              fontWeight: 500
            }}
          >
            Concluir
          </button>
        </div>
      </div>
    </div>
  )
}
