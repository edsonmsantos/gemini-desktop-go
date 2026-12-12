import React from 'react'
import { openArtifactFolder } from '../api'
import { FolderIcon, ListTodoIcon, SettingsIcon } from './icons'

interface ConversationHeaderProps {
  title?: string
  cwd?: string
  engineLabel?: string
  modelId?: string
  isNativeEngine?: boolean
  planActive?: boolean
  onTogglePlanMode?: () => void
  uiMode: 'simple' | 'complete'
  onToggleUIMode: () => void
  inspectorOpen: boolean
  onToggleInspector: () => void
  runningSubagentsCount?: number
  changedFilesCount?: number
  onOpenSettings?: () => void
}

function shortCwd(cwd?: string): string {
  if (!cwd) return ''
  const parts = cwd.split(/[/\\]/).filter(Boolean)
  if (parts.length <= 2) return cwd
  return `…/${parts.slice(-2).join('/')}`
}

export const ConversationHeader: React.FC<ConversationHeaderProps> = ({
  title,
  cwd,
  engineLabel,
  modelId,
  isNativeEngine,
  planActive,
  onTogglePlanMode,
  uiMode,
  onToggleUIMode,
  inspectorOpen,
  onToggleInspector,
  runningSubagentsCount = 0,
  changedFilesCount = 0,
  onOpenSettings
}) => {
  return (
    <header
      style={{
        height: 46,
        minHeight: 46,
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        gap: 10,
        padding: '0 16px',
        borderBottom: '1px solid var(--border-subtle)',
        backgroundColor: 'var(--bg-sidebar)',
        zIndex: 15
      }}
    >
      {/* Esquerda: Título + Workspace + Motor/Modelo + Modo Plano */}
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0, flex: 1 }}>
        <span
          style={{
            fontSize: 13,
            fontWeight: 600,
            color: 'var(--text-primary)',
            whiteSpace: 'nowrap',
            overflow: 'hidden',
            textOverflow: 'ellipsis',
            maxWidth: 260
          }}
          title={title || 'Nova conversa'}
        >
          {title || 'Nova conversa'}
        </span>

        {cwd && (
          <button
            type="button"
            onClick={() => void openArtifactFolder(cwd)}
            title={`Workspace: ${cwd} (clique para abrir no gerenciador)`}
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 4,
              padding: '2px 8px',
              borderRadius: 8,
              border: '1px solid var(--border-card)',
              backgroundColor: 'var(--bg-pill)',
              color: 'var(--text-secondary)',
              fontSize: 11,
              fontFamily: 'var(--font-mono)',
              cursor: 'pointer',
              maxWidth: 220,
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap'
            }}
          >
            <FolderIcon size={12} />
            <span style={{ overflow: 'hidden', textOverflow: 'ellipsis' }}>{shortCwd(cwd)}</span>
          </button>
        )}

        {(engineLabel || modelId) && (
          <button
            type="button"
            onClick={onOpenSettings}
            title="Motor ativo (clique para configurar)"
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 5,
              padding: '2px 8px',
              borderRadius: 8,
              border: '1px solid var(--border-subtle)',
              backgroundColor: 'transparent',
              color: 'var(--text-muted)',
              fontSize: 11,
              cursor: onOpenSettings ? 'pointer' : 'default',
              whiteSpace: 'nowrap'
            }}
          >
            <span
              style={{
                width: 6,
                height: 6,
                borderRadius: '50%',
                backgroundColor: isNativeEngine ? 'var(--success)' : 'var(--accent-blue)'
              }}
            />
            <span>{engineLabel || (isNativeEngine ? 'Nativo' : 'ACP')}</span>
            {modelId && <span style={{ opacity: 0.75 }}>· {modelId}</span>}
          </button>
        )}

        {(isNativeEngine || planActive) && onTogglePlanMode && (
          <button
            type="button"
            onClick={onTogglePlanMode}
            title="Alternar Modo Plano (/plan)"
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 4,
              padding: '2px 8px',
              borderRadius: 8,
              border: planActive ? '1px solid var(--accent-blue)' : '1px solid var(--border-card)',
              backgroundColor: planActive ? 'rgba(66,133,244,0.16)' : 'transparent',
              color: planActive ? 'var(--accent-blue)' : 'var(--text-muted)',
              fontSize: 11,
              fontWeight: 600,
              cursor: 'pointer',
              whiteSpace: 'nowrap'
            }}
          >
            <ListTodoIcon size={12} />
            <span>{planActive ? 'Plano ativo' : 'Modo Plano'}</span>
          </button>
        )}
      </div>

      {/* Direita: Alternar UI Simples/Completa + Abrir/Fechar Inspetor */}
      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
        <button
          type="button"
          onClick={onToggleUIMode}
          title={uiMode === 'complete' ? 'Alternar para Modo Simples' : 'Alternar para Modo Completo (DeepSeek)'}
          style={{
            display: 'inline-flex',
            alignItems: 'center',
            gap: 5,
            padding: '4px 10px',
            borderRadius: 10,
            border: '1px solid var(--border-card)',
            backgroundColor: 'var(--bg-pill)',
            color: 'var(--text-secondary)',
            fontSize: 12,
            fontWeight: 500,
            cursor: 'pointer'
          }}
        >
          <SettingsIcon size={12} />
          <span>{uiMode === 'complete' ? 'UI: Completa' : 'UI: Simples'}</span>
        </button>

        {uiMode === 'complete' && (
          <button
            type="button"
            onClick={onToggleInspector}
            title={inspectorOpen ? 'Recolher inspetor direito' : 'Expandir inspetor direito'}
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 6,
              padding: '4px 10px',
              borderRadius: 10,
              border: inspectorOpen ? '1px solid var(--accent-blue)' : '1px solid var(--border-card)',
              backgroundColor: inspectorOpen ? 'rgba(66,133,244,0.16)' : 'var(--bg-pill)',
              color: inspectorOpen ? 'var(--accent-blue)' : 'var(--text-primary)',
              fontSize: 12,
              fontWeight: 600,
              cursor: 'pointer'
            }}
          >
            <span>Inspetor</span>
            {runningSubagentsCount > 0 && (
              <span
                style={{
                  fontSize: 10,
                  padding: '0 5px',
                  borderRadius: 8,
                  backgroundColor: 'var(--accent-blue)',
                  color: '#fff'
                }}
              >
                {runningSubagentsCount} sub
              </span>
            )}
            {changedFilesCount > 0 && (
              <span
                style={{
                  fontSize: 10,
                  padding: '0 5px',
                  borderRadius: 8,
                  backgroundColor: 'var(--bg-card)',
                  color: 'var(--text-secondary)'
                }}
              >
                {changedFilesCount} Δ
              </span>
            )}
          </button>
        )}
      </div>
    </header>
  )
}
