export type ToolCallStatus = 'pending' | 'in_progress' | 'completed' | 'failed'

export interface ToolCall {
  id: string
  status: ToolCallStatus
  title: string
  kind?: string
  name?: string
  rawInput?: Record<string, unknown>
  rawOutput?: string
  screenshot?: string
}

export interface PlanEntry {
  content: string
  status: string
  priority?: string
}

export interface Plan {
  entries: PlanEntry[]
}

export interface PermissionOption {
  optionId: string
  name: string
  kind: string
}

export interface PermissionRequest {
  callId: string
  options?: PermissionOption[]
  toolCall: ToolCall
}

export interface Conversation {
  id: string
  title: string
  agent: string
  modelId: string
  modeId?: string
  folder?: string
  cwd: string
  sessionId: string
  createdAt: number
  updatedAt: number
}

export interface FolderInfo {
  name: string
  count: number
}

export interface Message {
  id: number | string // number do backend; string em mensagens otimistas (makeTempId)
  conversationId: string
  seq: number
  role: 'user' | 'assistant' | 'thought' | 'tool_call' | 'plan' | 'permission' | 'error'
  content: string
  meta?: string
  createdAt: number
}

export interface Workspace {
  cwd: string
  lastUsedAt: number
}

export interface Model {
  id: string
  name: string
  description?: string
  isDefault?: boolean
}

export interface ModeInfo {
  id: string
  name: string
  description?: string
}

export interface ModesInfo {
  currentModeId?: string
  current?: string
  availableModes?: ModeInfo[]
  available?: ModeInfo[]
}

export interface TierInfo {
  name: string
  id?: string
  upgradeUri?: string
}

export interface Skill {
  slug: string
  name: string
  description: string
  scope: 'user' | 'workspace'
  path: string
}

export interface SkillsResponse {
  skills: Skill[]
  userDir: string
  workspaceDir: string | null
}

export interface MCPServer {
  name: string
  type: string
  status: 'enabled' | 'disabled' | 'other'
  command: string
}

export interface MCPResponse {
  servers: MCPServer[]
  available: boolean
}

export interface SearchResult {
  conversationId: string
  title: string
  cwd: string
  snippet: string
  updatedAt: number
}

export interface ConfigOption {
  id: string
  name: string
  category?: string
  type?: string
  currentValue?: unknown
  options?: Array<Record<string, unknown>>
}

export interface CapabilitiesResponse {
  modes?: ModesInfo | null
  tier?: TierInfo | null
  configOptions?: ConfigOption[]
}

export interface AgentInfo {
  email: string | null
  tier?: TierInfo | null
}

export interface WSEvent {
  type:
    | 'message_chunk'
    | 'thought_chunk'
    | 'tool_call'
    | 'plan'
    | 'permission_request'
    | 'turn_done'
    | 'error'
    | 'browser_approval_requested'
    | 'update_available'
    | 'update_status'
    | 'license_status'
    | 'conversations_updated'
    | 'schedule_run_updated'
    | 'telegram_status'
  sessionId?: string
  conversationId?: string
  messageChunk?: { text: string }
  thoughtChunk?: { text: string }
  toolCall?: ToolCall
  plan?: Plan
  permissionRequest?: PermissionRequest
  turnDone?: { stopReason: string }
  error?: { msg: string }
  browserApproval?: { id: string; tool: string; summary: string; targetUrl: string }
  update?: UpdateInfo
  status?: 'idle' | 'checking' | 'downloading' | 'ready' | 'error'
  license?: LicenseStatus
  taskId?: string
  run?: ScheduledRun
  telegram?: TelegramStatus
}

export interface UpdateInfo {
  version: string
  url: string
  sha256: string
  size: number
  notes?: string
  releasedAt?: string
}

export interface Artifact {
  path: string
  name: string
  size: number
  modified: number
}

export interface AgentAuthStatus {
  determined: boolean
  authenticated: boolean
  account?: string
  source?: string
  checkedAt?: string
}

export interface AgentAuthResponse extends AgentAuthStatus {
  pending: boolean
  error?: string
}

export type LicenseReason =
  | 'not_licensed'
  | 'suspended'
  | 'expired'
  | 'device_limit_reached'
  | 'no_identity'
  | 'offline'
  | 'not_configured'

export interface LicenseStatus {
  determined: boolean
  licensed: boolean
  reason?: LicenseReason
  email?: string
  plan?: string
  expiresAt?: string
  maxDevices?: number
  devicesUsed?: number
  deviceName?: string
  validUntil?: string
  source?: string
  checkedAt?: string
  error?: string
}

export interface DiagnosticsInfo {
  agentBinary: string
  agentFound: boolean
  agentAlive: boolean
  agentAuthenticated?: boolean
  agentAuthDetermined?: boolean
  agentAccount?: string | null
  googleEmail: string | null
  dbOk: boolean
  port: number
  appVersion?: string
  os?: string
  arch?: string
  goVersion?: string
  developerMode?: boolean
  updateChannel?: string
  report?: string
}

export interface ChangedFile {
  path: string
  status: string
}

export interface ChangedFilesResponse {
  files: ChangedFile[]
  available: boolean
  reason?: string
}

export interface FileDiffResponse {
  path: string
  oldText: string
  newText: string
}

export type ExecutionMode = 'ask' | 'full' | 'total'

export interface RuntimeConfig {
  developerMode: boolean
  updateChannel: string
  port: number
  baseUrl: string
  agent: string
  autoUpdateCheck: boolean
  defaultExecutionMode: ExecutionMode
}

export interface WorkspaceInstructionFile {
  filename: string
  path: string
  content: string
  exists: boolean
}

export interface OnboardingStatus {
  done: boolean
}

export interface FileContent {
  kind: 'text' | 'image'
  mime: string
  content: string
}

export interface SourceResolution {
  from: string
  to: string
  status: number
}

export interface SavedPrompt {
  id: string
  title: string
  content: string
  scope?: 'user' | 'dev'
  createdAt?: number
  updatedAt?: number
}

export interface BrowserStatus {
  connected: boolean
  mode?: string
  extensionConnected: boolean
  port: number
  approvalsPending: number
  daemon: 'go' | 'node' | 'unknown'
  reason?: string
}

export interface BrowserApproval {
  id: string
  tool?: string
  name?: string
  args?: Record<string, unknown>
  arguments?: Record<string, unknown>
  createdAt?: number
  [key: string]: unknown
}

export interface BrowserWizardBrowser {
  browser: string
  detected: boolean
  policyApplied: boolean
}

export interface BrowserWizardState {
  agentFound: boolean
  browsers: BrowserWizardBrowser[]
  extensionConnected: boolean
  updateBaseURL: string
  daemon?: string
}

export interface InstallPolicyResponse {
  ok: boolean
  target: string
  nextSteps: string
}

export interface RemovePolicyResponse {
  ok: boolean
  target: string
}

export type SettingsTab = 'general' | 'mcp' | 'skills' | 'prompts' | 'schedules' | 'telegram' | 'browser' | 'developer'

export interface ScheduledTask {
  id: string
  name: string
  prompt: string
  cwd: string
  modelId?: string
  executionMode: ExecutionMode
  scheduleExpr: string
  reuseConversation: boolean
  notifyTelegram: boolean
  enabled: boolean
  nextRunAt: number
  lastRunAt: number
  lastStatus?: 'running' | 'success' | 'error' | ''
  lastError?: string
  lastConversationId?: string
  createdAt: number
  updatedAt: number
}

export interface ScheduledRun {
  id: number
  taskId: string
  conversationId?: string
  status: 'running' | 'success' | 'error'
  summary?: string
  error?: string
  startedAt: number
  finishedAt: number
}

export interface TelegramChat {
  chatId: number
  username?: string
  firstName?: string
  activeConversationId?: string
  defaultCwd?: string
  executionMode: ExecutionMode
  modelId?: string
  pairedAt: number
  lastMessageAt: number
}

export interface TelegramStatus {
  enabled: boolean
  connected: boolean
  botUsername?: string
  botName?: string
  hasToken: boolean
  tokenPreview?: string
  defaultCwd?: string
  defaultExecutionMode: ExecutionMode
  pairingCode?: string
  pairingExpiresAt?: number
  lastError?: string
  attachmentsCount?: number
  attachmentsBytes?: number
  chats: TelegramChat[]
}


