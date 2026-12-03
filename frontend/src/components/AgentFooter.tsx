import React from 'react'
import { ClockIcon, SettingsIcon } from './icons'
import { BrowserStatusPill } from './BrowserStatusPill'
import { AgentInfo, AgentAuthStatus } from '../types'

interface AgentFooterProps {
  agentInfo: AgentInfo | null
  agentAuth?: AgentAuthStatus | null
  onLogin?: () => void
  loginPending?: boolean
  theme: 'dark' | 'light'
  onToggleTheme: () => void
  onOpenSettings: () => void
  onOpenSchedules?: () => void
  onOpenBrowserSettings?: () => void
}

export const AgentFooter: React.FC<AgentFooterProps> = ({
  agentInfo,
  agentAuth,
  onLogin,
  loginPending = false,
  onOpenSettings,
  onOpenSchedules,
  onOpenBrowserSettings
}) => {
  const email = agentInfo?.email
  const account = agentAuth?.account || email
  const initial = account ? account.charAt(0).toUpperCase() : null
  const displayName = account ? (account.includes('@') ? account.split('@')[0] : account) : null
  // Só exibimos o estado deslogado quando a verificação foi concluída.
  const loggedOut = Boolean(agentAuth?.determined && !agentAuth.authenticated)

  return (
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        padding: '12px 14px',
        borderTop: '1px solid var(--border-subtle)',
        marginTop: 'auto',
        gap: 8
      }}
    >
      {/* Bloco de conta: usuário autenticado ou aviso de deslogado */}
      {account ? (
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 10,
            overflow: 'hidden',
            flex: 1,
            minWidth: 0,
            cursor: 'default'
          }}
          title={account}
        >
          <div
            style={{
              width: 32,
              height: 32,
              borderRadius: '50%',
              backgroundColor: '#1a73e8',
              color: '#ffffff',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              fontSize: 14,
              fontWeight: 600,
              flexShrink: 0,
              boxShadow: '0 1px 3px rgba(0,0,0,0.2)'
            }}
          >
            {initial}
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', overflow: 'hidden', minWidth: 0 }}>
            <span
              style={{
                fontSize: 13,
                fontWeight: 500,
                color: 'var(--text-primary)',
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis'
              }}
            >
              {displayName}
            </span>
            <span
              style={{
                fontSize: 11,
                color: 'var(--text-muted)',
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis'
              }}
            >
              {account}
            </span>
            {agentInfo?.tier?.name && (
              <span
                style={{
                  fontSize: 10,
                  color: 'var(--text-muted)',
                  whiteSpace: 'nowrap',
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                  marginTop: 1
                }}
              >
                {agentInfo.tier.name}
              </span>
            )}
          </div>
        </div>
      ) : loggedOut ? (
        <button
          type="button"
          onClick={onLogin}
          disabled={loginPending}
          title="O agente está deslogado. Entrar com sua conta Google."
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '6px 12px',
            borderRadius: 20,
            border: '1px solid var(--status-failed)',
            backgroundColor: 'rgba(234, 67, 53, 0.12)',
            color: 'var(--text-primary)',
            fontSize: 12,
            fontWeight: 500,
            cursor: loginPending ? 'wait' : 'pointer',
            opacity: loginPending ? 0.7 : 1,
            flexShrink: 0
          }}
        >
          <div
            style={{
              width: 20,
              height: 20,
              borderRadius: '50%',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              backgroundColor: 'var(--status-failed)',
              color: '#ffffff',
              fontSize: 11,
              fontWeight: 700
            }}
          >
            !
          </div>
          {loginPending ? 'Aguardando login…' : 'Deslogado · Entrar'}
        </button>
      ) : null}

      {/* Botões de Ação do Rodapé: indicador do navegador + automações + configurações */}
      <div style={{ display: 'flex', alignItems: 'center', gap: 4, marginLeft: account || loggedOut ? 0 : 'auto', flexShrink: 0 }}>
        <BrowserStatusPill onClick={onOpenBrowserSettings} compact />
        {onOpenSchedules && (
          <button
            onClick={onOpenSchedules}
            title="Automações & Bot Remoto"
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              width: 32,
              height: 32,
              borderRadius: '50%',
              color: 'var(--text-secondary)',
              transition: 'background 0.2s, color 0.2s'
            }}
            onMouseEnter={(e) => {
              e.currentTarget.style.backgroundColor = 'var(--bg-sidebar-hover)'
              e.currentTarget.style.color = 'var(--text-primary)'
            }}
            onMouseLeave={(e) => {
              e.currentTarget.style.backgroundColor = 'transparent'
              e.currentTarget.style.color = 'var(--text-secondary)'
            }}
          >
            <ClockIcon size={17} />
          </button>
        )}
        <button
          onClick={onOpenSettings}
          title="Configurações"
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            width: 34,
            height: 34,
            borderRadius: '50%',
            color: 'var(--text-secondary)',
            transition: 'background 0.2s, color 0.2s'
          }}
          onMouseEnter={(e) => {
            e.currentTarget.style.backgroundColor = 'var(--bg-sidebar-hover)'
            e.currentTarget.style.color = 'var(--text-primary)'
          }}
          onMouseLeave={(e) => {
            e.currentTarget.style.backgroundColor = 'transparent'
            e.currentTarget.style.color = 'var(--text-secondary)'
          }}
        >
          <SettingsIcon size={18} />
        </button>
      </div>
    </div>
  )
}
