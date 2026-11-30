import React from 'react'
import { UpdateInfo } from '../types'

interface UpdateBannerProps {
  update: UpdateInfo | null
  status?: 'idle' | 'checking' | 'downloading' | 'ready' | 'error'
  onInstall: () => void
  onDismiss: () => void
  isInstalling?: boolean
}

export const UpdateBanner: React.FC<UpdateBannerProps> = ({
  update,
  status = 'ready',
  onInstall,
  onDismiss,
  isInstalling = false
}) => {
  if (!update && status !== 'downloading') return null
  if (status === 'idle') return null

  const isDownloading = status === 'downloading'

  return (
    <div
      role="alert"
      style={{
        position: 'fixed',
        top: 16,
        left: '50%',
        transform: 'translateX(-50%)',
        zIndex: 9995,
        width: '90%',
        maxWidth: 580,
        backgroundColor: 'var(--bg-modal, #1e1f20)',
        border: '1px solid var(--accent, #4285f4)',
        borderRadius: 12,
        padding: '14px 18px',
        boxShadow: '0 12px 32px rgba(0, 0, 0, 0.5), 0 0 16px rgba(66, 133, 244, 0.25)',
        backdropFilter: 'blur(8px)',
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
        animation: 'slideDown 0.25s ease-out'
      }}
    >
      <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 12 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <div
            style={{
              width: 32,
              height: 32,
              borderRadius: 8,
              backgroundColor: 'rgba(66, 133, 244, 0.15)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              color: 'var(--accent, #4285f4)',
              flexShrink: 0
            }}
          >
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
              <polyline points="7 10 12 15 17 10" />
              <line x1="12" y1="15" x2="12" y2="3" />
            </svg>
          </div>
          <div>
            <div style={{ fontWeight: 600, fontSize: 14, color: 'var(--text-primary, #ffffff)' }}>
              {isDownloading
                ? `Baixando atualização ${update?.version || ''}...`
                : `Nova versão ${update?.version || ''} pronta para instalar`}
            </div>
            <div style={{ fontSize: 12, color: 'var(--text-secondary, #9aa0a6)', marginTop: 2 }}>
              {isDownloading
                ? 'O download está sendo realizado em segundo plano. Avisaremos assim que concluir.'
                : update?.notes
                ? update.notes
                : 'O aplicativo será reiniciado para aplicar a atualização com segurança.'}
            </div>
          </div>
        </div>

        <button
          onClick={onDismiss}
          disabled={isInstalling}
          style={{
            background: 'none',
            border: 'none',
            color: 'var(--text-secondary, #9aa0a6)',
            cursor: isInstalling ? 'default' : 'pointer',
            padding: 4,
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            borderRadius: 4
          }}
          title="Fechar por enquanto"
        >
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
            <line x1="18" y1="6" x2="6" y2="18" />
            <line x1="6" y1="6" x2="18" y2="18" />
          </svg>
        </button>
      </div>

      <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 10, marginTop: 4 }}>
        <button
          type="button"
          onClick={onDismiss}
          disabled={isInstalling}
          style={{
            padding: '6px 14px',
            fontSize: 13,
            fontWeight: 500,
            borderRadius: 6,
            border: '1px solid var(--border-subtle, #3c4043)',
            backgroundColor: 'transparent',
            color: 'var(--text-secondary, #9aa0a6)',
            cursor: isInstalling ? 'not-allowed' : 'pointer',
            transition: 'background-color 0.15s'
          }}
        >
          Depois
        </button>
        {isDownloading ? (
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 8,
              padding: '6px 14px',
              fontSize: 12,
              color: 'var(--accent, #4285f4)'
            }}
          >
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" style={{ animation: 'spin 1s linear infinite' }}>
              <path d="M21 12a9 9 0 1 1-6.219-8.56" />
            </svg>
            Baixando em segundo plano...
          </div>
        ) : (
          <button
            type="button"
            onClick={onInstall}
            disabled={isInstalling}
            style={{
              padding: '6px 16px',
              fontSize: 13,
              fontWeight: 600,
              borderRadius: 6,
              border: 'none',
              backgroundColor: 'var(--accent, #4285f4)',
              color: '#ffffff',
              cursor: isInstalling ? 'wait' : 'pointer',
              display: 'flex',
              alignItems: 'center',
              gap: 6,
              transition: 'opacity 0.15s',
              opacity: isInstalling ? 0.7 : 1
            }}
          >
            {isInstalling ? (
              <>
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" style={{ animation: 'spin 1s linear infinite' }}>
                  <path d="M21 12a9 9 0 1 1-6.219-8.56" />
                </svg>
                Atualizando...
              </>
            ) : (
              'Atualizar agora'
            )}
          </button>
        )}
      </div>
    </div>
  )
}
