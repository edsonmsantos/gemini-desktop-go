import { AgentInfo, Artifact, BrowserApproval, BrowserStatus, BrowserWizardState, CapabilitiesResponse, Conversation, DiagnosticsInfo, FileContent, FolderInfo, InstallPolicyResponse, MCPResponse, MCPServer, Message, Model, RemovePolicyResponse, RuntimeConfig, SavedPrompt, SearchResult, SkillsResponse, SourceResolution, UpdateInfo, Workspace, WorkspaceInstructionFile, WSEvent } from './types'

declare module 'react' {
  // Permite custom properties (--var) em objetos de estilo
  interface CSSProperties {
    [key: `--${string}`]: string | undefined
  }
}

declare global {
  interface Window {
    runtime?: {
      OnFileDrop?: (cb: (x: number, y: number, paths: string[]) => void, useDropTarget?: boolean) => void
      OnFileDropOff?: () => void
    }
    __GMD_API__?: string
    __GEMINI_TOKEN__?: string
    __GEMINI_DESKTOP_CONFIG__?: {
      port?: number
      baseUrl?: string
    }
    go?: {
      main?: {
        App?: {
          GetServerURL?: () => Promise<string>
          GetConfig?: () => Promise<{ port: number; baseUrl: string; agent: string; token?: string; developerMode?: boolean; updateChannel?: string }>
          SetDeveloperMode?: (enabled: boolean) => Promise<void>
          SelectDirectory?: () => Promise<string>
          SelectFiles?: () => Promise<string[]>
          SavePdfDialog?: (title: string, markdown: string) => Promise<string>
          OpenArtifact?: (path: string) => Promise<string>
          RevealArtifact?: (path: string) => Promise<string>
          InstallUpdate?: () => Promise<void>
          RevealLogsFolder?: () => Promise<string>
          CheckForUpdateNow?: () => Promise<string>
        }
      }
    }
  }
}

let tokenPromise: Promise<string | undefined> | null = null

export async function ensureSessionToken(): Promise<string | undefined> {
  if (typeof window === 'undefined') return undefined
  if (window.__GEMINI_TOKEN__) return window.__GEMINI_TOKEN__
  if (window.go?.main?.App?.GetConfig) {
    if (!tokenPromise) {
      tokenPromise = window.go.main.App.GetConfig()
        .then((cfg: any) => {
          if (cfg?.token) {
            window.__GEMINI_TOKEN__ = cfg.token
          }
          return window.__GEMINI_TOKEN__
        })
        .catch(() => undefined)
    }
    return tokenPromise
  }
  return undefined
}

export async function authFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  let token = typeof window !== 'undefined' ? window.__GEMINI_TOKEN__ : undefined
  if (!token) {
    token = await ensureSessionToken()
  }
  if (!token) {
    return fetch(input, init)
  }
  const headers = new Headers(init?.headers || {})
  if (!headers.has('X-Gemini-Token')) {
    headers.set('X-Gemini-Token', token)
  }
  return fetch(input, { ...init, headers })
}

export function getBaseURL(): string {
  if (window.__GMD_API__) {
    return window.__GMD_API__
  }
  if (window.__GEMINI_DESKTOP_CONFIG__?.baseUrl) {
    return window.__GEMINI_DESKTOP_CONFIG__.baseUrl
  }
  if (typeof window !== 'undefined' && window.location && window.location.origin && window.location.origin.startsWith('http://127.0.0.1:')) {
    return window.location.origin
  }
  return 'http://127.0.0.1:8399'
}

export function getWSURL(): string {
  const base = getBaseURL()
  const token = typeof window !== 'undefined' ? window.__GEMINI_TOKEN__ : undefined
  const url = base.replace(/^http/, 'ws') + '/api/stream'
  return token ? `${url}?token=${encodeURIComponent(token)}` : url
}

export async function fetchAgentInfo(): Promise<AgentInfo> {
  const res = await authFetch(`${getBaseURL()}/api/agent-info`)
  if (!res.ok) {
    return { email: null }
  }
  return res.json()
}

export async function fetchModels(): Promise<Model[]> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/models`)
    if (!res.ok) return []
    return (await res.json()) ?? []
  } catch {
    return []
  }
}

export async function fetchWorkspaces(): Promise<Workspace[]> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/workspaces`)
    if (!res.ok) return []
    return (await res.json()) ?? []
  } catch {
    return []
  }
}

export async function fetchConversations(): Promise<Conversation[]> {
  const res = await authFetch(`${getBaseURL()}/api/conversations`)
  if (!res.ok) {
    throw new Error('Falha ao listar conversas')
  }
  return (await res.json()) ?? []
}

export async function fetchConversation(id: string): Promise<{ conversation: Conversation; messages: Message[] }> {
  const res = await authFetch(`${getBaseURL()}/api/conversations/${encodeURIComponent(id)}`)
  if (!res.ok) {
    throw new Error('Falha ao carregar conversa')
  }
  const data = await res.json()
  return { conversation: data.conversation, messages: data.messages ?? [] }
}

export async function createConversation(cwd?: string, modelId?: string, modeId?: string): Promise<{
  id: string
  title: string
  sessionId: string
  cwd: string
  modelId: string
  modeId?: string
}> {
  const payload: Record<string, string> = {}
  if (cwd) payload.cwd = cwd
  if (modelId) payload.modelId = modelId
  if (modeId) payload.modeId = modeId

  const res = await authFetch(`${getBaseURL()}/api/conversations`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  })
  if (!res.ok) {
    const errText = await res.text()
    throw new Error(errText || 'Falha ao criar conversa')
  }
  return res.json()
}

export async function fetchCapabilities(conversationId: string): Promise<CapabilitiesResponse> {
  const res = await authFetch(`${getBaseURL()}/api/conversations/${encodeURIComponent(conversationId)}/capabilities`)
  if (!res.ok) {
    return { modes: null, tier: null, configOptions: [] }
  }
  return res.json()
}

export async function setConversationMode(conversationId: string, modeId: string): Promise<{ status: string; modeId: string }> {
  const res = await authFetch(`${getBaseURL()}/api/conversations/${encodeURIComponent(conversationId)}/mode`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ modeId })
  })
  if (!res.ok) {
    const errText = await res.text()
    throw new Error(errText || 'Falha ao alterar modo da conversa')
  }
  return res.json()
}

export async function patchConversation(id: string, updates: { title?: string; modelId?: string }): Promise<void> {
  const res = await authFetch(`${getBaseURL()}/api/conversations/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(updates)
  })
  if (!res.ok) {
    throw new Error('Falha ao atualizar conversa')
  }
}

export async function deleteConversation(id: string): Promise<void> {
  const res = await authFetch(`${getBaseURL()}/api/conversations/${encodeURIComponent(id)}`, {
    method: 'DELETE'
  })
  if (!res.ok) {
    throw new Error('Falha ao excluir conversa')
  }
}

export async function sendPrompt(conversationId: string, text: string, files?: string[]): Promise<void> {
  const payload: { text: string; files?: string[] } = { text }
  if (files && files.length > 0) {
    payload.files = files
  }

  const res = await authFetch(`${getBaseURL()}/api/conversations/${encodeURIComponent(conversationId)}/prompt`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  })
  if (!res.ok) {
    const errText = await res.text()
    throw new Error(errText || 'Falha ao enviar prompt')
  }
}

export async function selectDirectoryViaWails(): Promise<string | null> {
  if (window.go?.main?.App?.SelectDirectory) {
    try {
      const dir = await window.go.main.App.SelectDirectory()
      return dir && dir.trim() ? dir.trim() : null
    } catch {
      return null
    }
  }
  return null
}

export async function selectFilesViaWails(): Promise<string[] | null> {
  if (window.go?.main?.App?.SelectFiles) {
    try {
      const files = await window.go.main.App.SelectFiles()
      return files && files.length > 0 ? files : []
    } catch {
      return null
    }
  }
  return null
}

function arrayBufferToBase64(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer)
  const chunkSize = 0x8000
  let binary = ''
  for (let i = 0; i < bytes.length; i += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunkSize))
  }
  return btoa(binary)
}

// uploadAttachment salva um arquivo (print colado, drag & drop) no backend
// e devolve o caminho absoluto para anexar na conversa.
export async function uploadAttachment(file: File): Promise<string | null> {
  try {
    const dataBase64 = arrayBufferToBase64(await file.arrayBuffer())
    const res = await authFetch(`${getBaseURL()}/api/attachments`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ filename: file.name, dataBase64 })
    })
    if (!res.ok) return null
    const data = await res.json()
    return data.path || null
  } catch {
    return null
  }
}

// fetchArtifacts lista os arquivos criados/modificados no workspace da conversa
export async function fetchArtifacts(convId: string): Promise<Artifact[]> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/conversations/${encodeURIComponent(convId)}/artifacts`)
    if (!res.ok) return []
    const data = await res.json()
    return data.artifacts ?? []
  } catch {
    return []
  }
}

// exportResponsePdf salva uma resposta markdown como PDF em
// ~/Downloads/Gemini Desktop e devolve o caminho de exibição (~).
export async function exportResponsePdf(title: string, markdown: string): Promise<{ displayPath: string } | null> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/export/pdf`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ title, markdown })
    })
    if (!res.ok) return null
    const data = await res.json()
    return data.displayPath ? { displayPath: data.displayPath } : null
  } catch {
    return null
  }
}

// openExternalURL abre uma URL http/https no navegador padrão do sistema
// ou se for um caminho local de arquivo (artefato, screenshot, anexo), abre via App.OpenArtifact ou API segura
export async function openExternalURL(url: string): Promise<boolean> {
  let clean = url.trim()
  if (clean.startsWith('file://')) {
    try {
      clean = decodeURIComponent(clean.replace(/^file:\/\//, ''))
    } catch {
      clean = clean.replace(/^file:\/\//, '')
    }
  }
  try {
    if (!clean.startsWith("http://") && !clean.startsWith("https://")) {
      if (window.go?.main?.App?.OpenArtifact) {
        const err = await window.go.main.App.OpenArtifact(clean)
        return !err
      }
      const res = await authFetch(`${getBaseURL()}/api/artifacts/open`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path: clean })
      })
      return res.ok
    }
    const res = await authFetch(`${getBaseURL()}/api/open-url`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ url: clean })
    })
    return res.ok
  } catch {
    return false
  }
}

// openArtifactFolder abre a pasta do arquivo/diretório no gerenciador de arquivos do sistema
export async function openArtifactFolder(path: string): Promise<boolean> {
  let clean = path.trim()
  if (clean.startsWith('file://')) {
    try {
      clean = decodeURIComponent(clean.replace(/^file:\/\//, ''))
    } catch {
      clean = clean.replace(/^file:\/\//, '')
    }
  }
  try {
    if (window.go?.main?.App?.RevealArtifact) {
      const err = await window.go.main.App.RevealArtifact(clean)
      return !err
    }
    const res = await authFetch(`${getBaseURL()}/api/artifacts/reveal`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path: clean })
    })
    return res.ok
  } catch {
    return false
  }
}

// copyToClipboard copia texto para a área de transferência de forma robusta
// compatível com WebKitGTK / Wails (evita travamento de navigator.clipboard)
export async function copyToClipboard(text: string): Promise<boolean> {
  if (!text) return false
  try {
    if (navigator?.clipboard?.writeText) {
      const p = navigator.clipboard.writeText(text)
      const timeout = new Promise<never>((_, reject) =>
        setTimeout(() => reject(new Error('timeout')), 200)
      )
      await Promise.race([p, timeout])
      return true
    }
  } catch {}

  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.top = '-9999px'
    ta.style.left = '-9999px'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.focus()
    ta.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  } catch {
    return false
  }
}

// pasteClipboardImage lê a imagem da clipboard do sistema via backend
// (WebKitGTK não expõe imagens no evento paste) e devolve o caminho do anexo,
// ou null se não houver imagem.
export async function pasteClipboardImage(): Promise<string | null> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/clipboard/image`)
    if (!res.ok) return null
    const data = await res.json()
    return data.hasImage ? data.path || null : null
  } catch {
    return null
  }
}

// regenerateConversation descarta o último turno e reenvia o último prompt
// do usuário (com text opcional para a edição de mensagem).
export async function regenerateConversation(id: string, text?: string): Promise<{ status: string }> {
  const res = await authFetch(`${getBaseURL()}/api/conversations/${encodeURIComponent(id)}/regenerate`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(text !== undefined ? { text } : {})
  })
  if (!res.ok) {
    const errText = await res.text()
    throw new Error(errText || 'Falha ao regenerar resposta')
  }
  return res.json()
}

export async function resumeConversation(id: string): Promise<{ sessionId: string }> {
  const res = await authFetch(`${getBaseURL()}/api/conversations/${encodeURIComponent(id)}/resume`, {
    method: 'POST'
  })
  if (!res.ok) {
    throw new Error('Falha ao resumir conversa')
  }
  return res.json()
}

export async function respondPermission(callId: string, allow: boolean): Promise<void> {
  const res = await authFetch(`${getBaseURL()}/api/permission`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ callId, allow })
  })
  if (!res.ok) {
    throw new Error('Falha ao responder permissão')
  }
}

export async function cancelTurn(sessionId?: string): Promise<void> {
  const res = await authFetch(`${getBaseURL()}/api/cancel`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ sessionId: sessionId || '' })
  })
  if (!res.ok) {
    throw new Error('Falha ao cancelar turno')
  }
}

type EventCallback = (event: WSEvent) => void

export class WSManager {
  private ws: WebSocket | null = null
  private listeners: Set<EventCallback> = new Set()
  private reconnectTimer: number | null = null
  private backoffMs = 1000
  private maxBackoffMs = 10000
  private isDestroyed = false

  connect() {
    if (this.isDestroyed) return
    if (this.ws && (this.ws.readyState === WebSocket.OPEN || this.ws.readyState === WebSocket.CONNECTING)) {
      return
    }

    try {
      const url = getWSURL()
      this.ws = new WebSocket(url)

      this.ws.onopen = () => {
        this.backoffMs = 1000
      }

      this.ws.onmessage = (event) => {
        try {
          const parsed = JSON.parse(event.data) as WSEvent
          this.listeners.forEach((listener) => listener(parsed))
        } catch {
          // ignore malformed frame
        }
      }

      this.ws.onclose = () => {
        this.scheduleReconnect()
      }

      this.ws.onerror = () => {
        if (this.ws) {
          this.ws.close()
        }
      }
    } catch {
      this.scheduleReconnect()
    }
  }

  private scheduleReconnect() {
    if (this.isDestroyed || this.reconnectTimer !== null) return
    this.reconnectTimer = window.setTimeout(() => {
      this.reconnectTimer = null
      this.backoffMs = Math.min(this.backoffMs * 1.5, this.maxBackoffMs)
      this.connect()
    }, this.backoffMs)
  }

  subscribe(listener: EventCallback): () => void {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }

  destroy() {
    this.isDestroyed = true
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
    if (this.ws) {
      this.ws.close()
      this.ws = null
    }
    this.listeners.clear()
  }
}

export const wsManager = new WSManager()

const skillsClientCache = new Map<string, { data: SkillsResponse; timestamp: number }>()

export async function fetchSkills(cwd?: string, bypassCache = false): Promise<SkillsResponse> {
  const key = cwd || ''
  const cached = skillsClientCache.get(key)
  if (!bypassCache && cached && Date.now() - cached.timestamp < 30000) {
    return cached.data
  }
  const url = cwd ? `${getBaseURL()}/api/skills?cwd=${encodeURIComponent(cwd)}` : `${getBaseURL()}/api/skills`
  const res = await authFetch(url)
  if (!res.ok) {
    throw new Error('Falha ao carregar skills')
  }
  const data = (await res.json()) as SkillsResponse
  const normalized: SkillsResponse = { ...data, skills: data.skills ?? [] }
  skillsClientCache.set(key, { data: normalized, timestamp: Date.now() })
  return normalized
}

export async function fetchMCPServers(): Promise<MCPResponse> {
  const res = await authFetch(`${getBaseURL()}/api/mcp`)
  if (res.status === 503) {
    return { servers: [], available: false }
  }
  if (!res.ok) {
    throw new Error('Falha ao carregar servidores MCP')
  }
  const data = await res.json()
  return { servers: data.servers ?? [], available: !!data.available }
}

export async function toggleMCPServer(name: string, enable: boolean): Promise<{ name: string; status: string; server?: MCPServer }> {
  const res = await authFetch(`${getBaseURL()}/api/mcp/${encodeURIComponent(name)}/toggle`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ enable })
  })
  if (!res.ok) {
    const err = await res.text()
    throw new Error(err || 'Falha ao alterar estado do servidor MCP')
  }
  return res.json()
}

export async function searchConversations(query: string): Promise<SearchResult[]> {
  const trimmed = query.trim()
  if (!trimmed) return []
  const res = await authFetch(`${getBaseURL()}/api/search?q=${encodeURIComponent(trimmed)}`)
  if (!res.ok) {
    throw new Error('Falha ao pesquisar conversas')
  }
  const data = await res.json()
  return data.results || []
}

export async function fetchDiagnostics(): Promise<DiagnosticsInfo> {
  const res = await authFetch(`${getBaseURL()}/api/diagnostics`)
  if (!res.ok) {
    throw new Error('Falha ao obter diagnósticos')
  }
  return res.json()
}

export async function fetchOnboardingStatus(): Promise<boolean> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/onboarding/status`)
    if (!res.ok) return true // fallback seguro para não travar o app
    const data = await res.json()
    return Boolean(data.done)
  } catch {
    return true
  }
}

export async function markOnboardingDone(): Promise<boolean> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/onboarding/done`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({})
    })
    if (!res.ok) return false
    const data = await res.json()
    return Boolean(data.done)
  } catch {
    return false
  }
}

export async function fetchFileContent(path: string): Promise<FileContent | null> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/files/content`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path })
    })
    if (!res.ok) {
      return null
    }
    return res.json()
  } catch {
    return null
  }
}

export async function resolveSources(urls: string[]): Promise<SourceResolution[]> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/sources/resolve`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ urls })
    })
    if (!res.ok) return []
    const data = await res.json()
    return data.resolved ?? []
  } catch {
    return []
  }
}

export async function fetchSavedPrompts(): Promise<SavedPrompt[]> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/prompts`)
    if (!res.ok) return []
    const data = await res.json()
    return data ?? []
  } catch {
    return []
  }
}

export async function createSavedPrompt(title: string, content: string): Promise<SavedPrompt | null> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/prompts`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ title, content })
    })
    if (!res.ok) return null
    return res.json()
  } catch {
    return null
  }
}

export async function updateSavedPrompt(
  id: string,
  data: { title?: string; content?: string }
): Promise<SavedPrompt | null> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/prompts/${id}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(data)
    })
    if (!res.ok) return null
    return res.json()
  } catch {
    return null
  }
}

export async function deleteSavedPrompt(id: string): Promise<boolean> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/prompts/${id}`, {
      method: 'DELETE'
    })
    return res.ok
  } catch {
    return false
  }
}

export async function fetchFolders(): Promise<FolderInfo[]> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/folders`)
    if (!res.ok) return []
    const data = await res.json()
    return data.folders ?? []
  } catch {
    return []
  }
}

export async function setConversationFolder(id: string, folder: string): Promise<{ id: string; folder: string }> {
  const res = await authFetch(`${getBaseURL()}/api/conversations/${encodeURIComponent(id)}/folder`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ folder })
  })
  if (!res.ok) {
    const errText = await res.text()
    throw new Error(errText || 'Falha ao definir pasta da conversa')
  }
  return res.json()
}

export async function deleteFolder(name: string): Promise<{ count: number }> {
  const res = await authFetch(`${getBaseURL()}/api/folders/${encodeURIComponent(name)}`, {
    method: 'DELETE'
  })
  if (!res.ok) {
    const errText = await res.text()
    throw new Error(errText || 'Falha ao excluir pasta')
  }
  return res.json()
}

export async function fetchBrowserStatus(): Promise<BrowserStatus> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/browser/status`)
    if (!res.ok) {
      return {
        connected: false,
        extensionConnected: false,
        port: 9223,
        approvalsPending: 0,
        daemon: 'unknown',
        reason: 'Falha ao verificar status'
      }
    }
    return res.json()
  } catch {
    return {
      connected: false,
      extensionConnected: false,
      port: 9223,
      approvalsPending: 0,
      daemon: 'unknown',
      reason: 'Ponte não encontrada'
    }
  }
}

export async function fetchBrowserApprovals(): Promise<BrowserApproval[]> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/browser/approvals`)
    if (!res.ok) {
      return []
    }
    return (await res.json()) ?? []
  } catch {
    return []
  }
}

export async function resolveBrowserApproval(id: string, approve: boolean): Promise<boolean> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/browser/approvals/${encodeURIComponent(id)}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ approve })
    })
    return res.ok
  } catch {
    return false
  }
}

export async function fetchBrowserWizardState(): Promise<BrowserWizardState> {
  const res = await authFetch(`${getBaseURL()}/api/browser/wizard/state`)
  if (!res.ok) {
    throw new Error('Falha ao obter estado do assistente do navegador')
  }
  return res.json()
}

export interface ExtractExtensionResponse {
  ok: boolean
  path: string
}

export async function extractBrowserExtension(): Promise<ExtractExtensionResponse> {
  const res = await authFetch(`${getBaseURL()}/api/browser/extension/extract`, { method: 'POST' })
  if (!res.ok) {
    const data = await res.json().catch(() => ({}))
    throw new Error(data.error || 'Falha ao extrair a extensão embutida')
  }
  return res.json()
}

export async function installBrowserPolicy(browser: string, updateUrl?: string): Promise<InstallPolicyResponse> {
  const res = await authFetch(`${getBaseURL()}/api/browser/install-policy`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ browser, updateUrl })
  })
  if (!res.ok) {
    const data = await res.json().catch(() => ({}))
    throw new Error(data.error || 'Falha ao instalar política do navegador')
  }
  return res.json()
}

export async function removeBrowserPolicy(browser: string): Promise<RemovePolicyResponse> {
  const res = await authFetch(`${getBaseURL()}/api/browser/remove-policy`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ browser })
  })
  if (!res.ok) {
    const data = await res.json().catch(() => ({}))
    throw new Error(data.error || 'Falha ao remover política do navegador')
  }
  return res.json()
}

export async function installUpdate(): Promise<void> {
  if (window.go?.main?.App?.InstallUpdate) {
    return window.go.main.App.InstallUpdate()
  }
  throw new Error('InstallUpdate não está disponível no runtime atual (apenas em modo desktop Wails)')
}

export interface UpdaterStatusResponse {
  currentVersion: string
  status: 'idle' | 'checking' | 'downloading' | 'ready' | 'error'
  update?: UpdateInfo | null
  error?: string
}

export async function fetchUpdaterStatus(): Promise<UpdaterStatusResponse | null> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/updater/status`)
    if (!res.ok) return null
    return res.json()
  } catch {
    return null
  }
}

export async function checkUpdaterNow(): Promise<UpdaterStatusResponse | null> {
  try {
    if (window.go?.main?.App?.CheckForUpdateNow) {
      await window.go.main.App.CheckForUpdateNow()
    }
    const res = await authFetch(`${getBaseURL()}/api/updater/check`, { method: 'POST' })
    if (!res.ok) return null
    return res.json()
  } catch {
    return null
  }
}

export async function revealLogsFolder(): Promise<boolean> {
  try {
    if (window.go?.main?.App?.RevealLogsFolder) {
      const err = await window.go.main.App.RevealLogsFolder()
      return !err
    }
    const res = await authFetch(`${getBaseURL()}/api/logs/reveal`, { method: 'POST' })
    return res.ok
  } catch {
    return false
  }
}

export async function fetchLogsTail(): Promise<{ path: string; size: number; content: string } | null> {
  try {
    const res = await authFetch(`${getBaseURL()}/api/logs/tail`)
    if (!res.ok) return null
    return res.json()
  } catch {
    return null
  }
}

export async function getRuntimeConfig(): Promise<RuntimeConfig> {
  const res = await authFetch(`${getBaseURL()}/api/config`)
  if (!res.ok) throw new Error(`Falha ao obter configuração (${res.status})`)
  return res.json()
}

export async function updateRuntimeConfig(updates: { developerMode?: boolean; updateChannel?: string; autoUpdateCheck?: boolean }): Promise<RuntimeConfig> {
  const res = await authFetch(`${getBaseURL()}/api/config`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(updates),
  })
  if (!res.ok) throw new Error(`Falha ao atualizar configuração (${res.status})`)
  return res.json()
}

export async function getWorkspaceInstructionFile(cwd?: string): Promise<WorkspaceInstructionFile> {
  const query = cwd ? `?cwd=${encodeURIComponent(cwd)}` : ''
  const res = await authFetch(`${getBaseURL()}/api/workspace/instruction-file${query}`)
  if (!res.ok) throw new Error(`Falha ao carregar arquivo de instruções (${res.status})`)
  return res.json()
}

export async function saveWorkspaceInstructionFile(cwd: string, filename: string, content: string): Promise<{ ok: boolean; path: string }> {
  const res = await authFetch(`${getBaseURL()}/api/workspace/instruction-file`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ cwd, filename, content }),
  })
  if (!res.ok) throw new Error(`Falha ao salvar arquivo de instruções (${res.status})`)
  return res.json()
}





