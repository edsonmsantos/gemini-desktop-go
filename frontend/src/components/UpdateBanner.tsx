import React, { useState } from 'react'
import { UpdateInfo } from '../types'
import { scheduleInstallOnQuit } from '../api'

interface UpdateBannerProps {
  update: UpdateInfo | null
  status?: 'idle' | 'checking' | 'downloading' | 'ready' | 'error' | 'scheduled'
  onInstall: () => void
  onDismiss: () => void
  isInstalling?: boolean
  /** Há um turno em andamento: instalar agora mataria a resposta em curso. */
  isStreaming?: boolean
  /** A atualização já está agendada para ser aplicada ao fechar o app. */
  updateScheduled?: boolean
  /** Notifica o App quando o agendamento é criado. */
  onScheduledChange?: (scheduled: boolean) => void
}

export const UpdateBanner: React.FC<UpdateBannerProps> = ({
  update,
  status = 'ready',
  onInstall,
  onDismiss,
  isInstalling = false,
  isStreaming = false,
  updateScheduled = false,
  onScheduledChange
}) => {
  const [isScheduling, setIsScheduling] = useState<boolean>(false)
  const [scheduleError, setScheduleError] = useState<string | null>(null)

  if (!update && status !== 'downloading') return null
  if (status === 'idle' && !update) return null

  const isDownloading = status === 'downloading'
  const scheduled = updateScheduled || status === 'scheduled'
  const actionsDisabled = isInstalling || isScheduling

  const handleScheduleInstall = async () => {
    if (isScheduling) return
    setIsScheduling(true)
    setScheduleError(null)
    try {
      const err = await scheduleInstallOnQuit()
      if (err) {
        setScheduleError(err)
        return
      }
      onScheduledChange?.(true)
    } catch (error) {
      setScheduleError(
        error instanceof Error && error.message
          ? error.message
          : 'Não foi possível agendar a instalação ao sair.'
      )
    } finally {
      setIsScheduling(false)
    }
  }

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
        border: '1px solid var(--accent)',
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
              color: 'var(--accent)',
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
                : scheduled
                ? 'A atualização será instalada ao fechar o aplicativo.'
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

      {scheduleError && (
        <div style={{ fontSize: 12, color: 'var(--status-failed, #f28b82)', marginTop: 2 }}>
          {scheduleError}
        </div>
      )}

      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'flex-end', gap: 10, marginTop: 4 }}>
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
              color: 'var(--accent)'
            }}
          >
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" style={{ animation: 'spin 1s linear infinite' }}>
              <path d="M21 12a9 9 0 1 1-6.219-8.56" />
            </svg>
            Baixando em segundo plano...
          </div>
        ) : scheduled ? (
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 8,
              padding: '6px 14px',
              fontSize: 12,
              fontWeight: 500,
              color: 'var(--accent)'
            }}
          >
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
              <path d="M22 11.08V12a10 10 0 1 1-5.93-9.14" />
              <polyline points="22 4 12 14.01 9 11.01" />
            </svg>
            Instalação agendada ao sair
          </div>
        ) : (
          <>
            <button
              type="button"
              onClick={handleScheduleInstall}
              disabled={actionsDisabled}
              title="Aplicar a atualização quando o aplicativo for fechado"
              style={{
                padding: '6px 14px',
                fontSize: 13,
                fontWeight: 500,
                borderRadius: 6,
                border: '1px solid var(--border-subtle, #3c4043)',
                backgroundColor: 'transparent',
                color: 'var(--text-secondary, #9aa0a6)',
                cursor: actionsDisabled ? 'not-allowed' : 'pointer',
                display: 'flex',
                alignItems: 'center',
                gap: 6,
                transition: 'background-color 0.15s',
                opacity: actionsDisabled ? 0.7 : 1
              }}
            >
              {isScheduling ? (
                <>
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" style={{ animation: 'spin 1s linear infinite' }}>
                    <path d="M21 12a9 9 0 1 1-6.219-8.56" />
                  </svg>
                  Agendando...
                </>
              ) : (
                'Instalar ao sair'
              )}
            </button>
            <span
              style={{ display: 'inline-flex' }}
              title={isStreaming ? 'Aguarde o turno terminar para atualizar.' : undefined}
            >
              <button
                type="button"
                onClick={onInstall}
                disabled={isInstalling || isStreaming}
                title={isStreaming ? 'Aguarde o turno terminar para atualizar.' : undefined}
                style={{
                  padding: '6px 16px',
                  fontSize: 13,
                  fontWeight: 600,
                  borderRadius: 6,
                  border: 'none',
                  backgroundColor: 'var(--accent)',
                  color: '#ffffff',
                  cursor: isInstalling ? 'wait' : isStreaming ? 'not-allowed' : 'pointer',
                  display: 'flex',
                  alignItems: 'center',
                  gap: 6,
                  transition: 'opacity 0.15s',
                  opacity: isInstalling ? 0.7 : isStreaming ? 0.55 : 1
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
            </span>
          </>
        )}
      </div>
    </div>
  )
}
