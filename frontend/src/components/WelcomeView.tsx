import React from 'react'
import { PromptBar } from './PromptBar'
import { ContextUsage, Model, ModesInfo } from '../types'

// Sugestões da tela inicial: clicar envia o texto direto (mesmo caminho do composer).
const SUGGESTIONS = [
  'Explicar um conceito',
  'Refatorar um código',
  'Analisar um arquivo',
  'Pesquisar algo'
]

interface WelcomeViewProps {
  draftResetKey?: number
  onSend: (text: string) => void
  isStreaming: boolean
  models: Model[]
  selectedModelId: string
  onSelectModel: (id: string) => void
  modes?: ModesInfo | null
  selectedModeId?: string
  onSelectMode?: (id: string) => void
  onCancel: () => void
  files?: string[]
  onAddFiles?: (files: string[]) => void
  onRemoveFile?: (index: number) => void
  cwd?: string
  locked?: boolean
  onLogin?: () => void
  loginPending?: boolean
  authError?: string | null
  isNativeEngine?: boolean
  planActive?: boolean
  onTogglePlanMode?: () => void
  contextUsage?: ContextUsage | null
  onCompact?: () => Promise<void> | void
  uiMode?: 'simple' | 'complete'
  reasoningEffort?: string
  onSelectReasoningEffort?: (effort: string) => void
}

export const WelcomeView: React.FC<WelcomeViewProps> = React.memo(({
  draftResetKey,
  onSend,
  isStreaming,
  models,
  selectedModelId,
  onSelectModel,
  modes,
  selectedModeId,
  onSelectMode,
  onCancel,
  files = [],
  onAddFiles,
  onRemoveFile,
  cwd,
  locked,
  onLogin,
  loginPending,
  authError,
  isNativeEngine,
  planActive,
  onTogglePlanMode,
  contextUsage,
  onCompact,
  uiMode,
  reasoningEffort,
  onSelectReasoningEffort
}) => {
  return (
    <div
      style={{
        position: 'relative',
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        justifyContent: 'center',
        flex: 1,
        height: '100%',
        padding: '0 24px',
        overflow: 'hidden'
      }}
    >
      {/* Glow radial azul característico na base (fiel à captura do Gemini) */}
      <div
        style={{
          position: 'absolute',
          bottom: 0,
          left: 0,
          right: 0,
          height: '60%',
          background: 'var(--accent-glow)',
          pointerEvents: 'none',
          zIndex: 0
        }}
      />

      <div
        style={{
          position: 'relative',
          zIndex: 1,
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          gap: 36,
          width: '100%',
          maxWidth: 820,
          marginTop: -60
        }}
      >
        <h1
          style={{
            fontSize: 34,
            fontWeight: 400,
            color: 'var(--text-primary)',
            letterSpacing: '-0.02em',
            textAlign: 'center'
          }}
        >
          Por onde começamos?
        </h1>

        <div style={{ width: '100%' }}>
          {/* Sugestões rápidas: enviam pelo mesmo caminho do PromptBar (onSend) */}
          {!locked && (
            <div
              style={{
                display: 'flex',
                gap: 8,
                flexWrap: 'wrap',
                justifyContent: 'center',
                maxWidth: 812,
                margin: '0 auto 16px auto'
              }}
            >
              {SUGGESTIONS.map((text) => (
                <button
                  key={text}
                  type="button"
                  onClick={() => onSend(text)}
                  style={{
                    padding: '8px 14px',
                    borderRadius: 20,
                    backgroundColor: 'var(--bg-pill)',
                    border: '1px solid var(--border-card)',
                    fontSize: 13,
                    color: 'var(--text-secondary)',
                    cursor: 'pointer',
                    transition: 'background 0.15s, color 0.15s'
                  }}
                  onMouseEnter={(e) => {
                    e.currentTarget.style.backgroundColor = 'var(--bg-pill-hover)'
                    e.currentTarget.style.color = 'var(--text-primary)'
                  }}
                  onMouseLeave={(e) => {
                    e.currentTarget.style.backgroundColor = 'var(--bg-pill)'
                    e.currentTarget.style.color = 'var(--text-secondary)'
                  }}
                >
                  {text}
                </button>
              ))}
            </div>
          )}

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
          />
        </div>
      </div>
    </div>
  )
})
