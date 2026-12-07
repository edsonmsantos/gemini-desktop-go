import React, { useEffect } from 'react'
import { createPortal } from 'react-dom'
import { CloseIcon, ExpandIcon } from './icons'
import { DiffViewer } from './DiffViewer'
import { FileDiffResponse } from '../types'

interface DiffFullScreenProps {
  diff: FileDiffResponse
  onClose: () => void
  onOpenFile?: () => void
  onOpenFolder?: () => void
  /** Ainda carregando o diff deste arquivo. */
  loading?: boolean
  /** Mensagem de erro (arquivo binário, falha de leitura...). */
  error?: string | null
}

/**
 * Visualizador de diff em tela cheia. Abre a partir do botão "Expandir" do
 * inspetor; fecha por botão, Esc ou clique no fundo.
 */
export const DiffFullScreen: React.FC<DiffFullScreenProps> = ({
  diff,
  onClose,
  onOpenFile,
  onOpenFolder,
  loading,
  error
}) => {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        onClose()
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [onClose])

  return createPortal(
    <div
      role="dialog"
      aria-modal="true"
      aria-label={`Diff de ${diff.path}`}
      onClick={onClose}
      style={{
        position: 'fixed',
        inset: 0,
        zIndex: 10050,
        backgroundColor: 'rgba(0,0,0,0.55)',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        padding: 16
      }}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        style={{
          width: '100%',
          height: '100%',
          maxWidth: '96vw',
          maxHeight: '94vh',
          display: 'flex',
          flexDirection: 'column',
          borderRadius: 12,
          border: '1px solid var(--border-card)',
          backgroundColor: 'var(--bg-modal)',
          boxShadow: '0 20px 60px rgba(0,0,0,0.5)',
          overflow: 'hidden'
        }}
      >
        {/* Cabeçalho */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '10px 14px',
            borderBottom: '1px solid var(--border-subtle)',
            flexShrink: 0
          }}
        >
          <ExpandIcon size={15} color="var(--accent-blue)" />
          <span
            style={{
              flex: 1,
              minWidth: 0,
              fontSize: 12.5,
              fontFamily: 'var(--font-mono)',
              color: 'var(--text-primary)',
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap'
            }}
            title={diff.path}
          >
            {diff.path}
          </span>
          {diff.truncated && (
            <span style={{ fontSize: 10.5, color: 'var(--text-muted)', flexShrink: 0 }}>
              cortado em 512 KB
            </span>
          )}
          {onOpenFile && (
            <button
              type="button"
              onClick={onOpenFile}
              style={headerButtonStyle}
              title="Abrir no editor"
            >
              Abrir no editor
            </button>
          )}
          {onOpenFolder && (
            <button
              type="button"
              onClick={onOpenFolder}
              style={headerButtonStyle}
              title="Abrir na pasta"
            >
              Abrir pasta
            </button>
          )}
          <button
            type="button"
            onClick={onClose}
            title="Fechar (Esc)"
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              width: 28,
              height: 28,
              borderRadius: 8,
              border: '1px solid var(--border-card)',
              backgroundColor: 'var(--bg-pill)',
              color: 'var(--text-secondary)',
              cursor: 'pointer',
              flexShrink: 0
            }}
          >
            <CloseIcon size={14} />
          </button>
        </div>

        {/* Diff ocupando o restante */}
        <div style={{ flex: 1, minHeight: 0, overflow: 'hidden', padding: 8 }}>
          {loading ? (
            <div style={{ padding: 16, fontSize: 13, color: 'var(--text-muted)' }}>Carregando diff...</div>
          ) : error ? (
            <div style={{ padding: 16, fontSize: 13, color: 'var(--status-failed)' }}>{error}</div>
          ) : diff.binary ? (
            <div style={{ padding: 16, fontSize: 13, color: 'var(--text-muted)' }}>
              Arquivo binário — não há diff textual para exibir.
            </div>
          ) : (
            <DiffViewer
              oldString={diff.oldText || ''}
              newString={diff.newText || ''}
              filePath={undefined}
              maxHeight="calc(94vh - 90px)"
            />
          )}
        </div>
      </div>
    </div>,
    document.body
  )
}

const headerButtonStyle: React.CSSProperties = {
  display: 'inline-flex',
  alignItems: 'center',
  padding: '4px 10px',
  borderRadius: 8,
  border: '1px solid var(--border-card)',
  backgroundColor: 'var(--bg-pill)',
  color: 'var(--text-secondary)',
  fontSize: 11.5,
  cursor: 'pointer',
  flexShrink: 0
}
