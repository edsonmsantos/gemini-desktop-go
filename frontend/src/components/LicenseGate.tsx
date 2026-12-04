import React from 'react'
import { LicenseStatus } from '../types'

interface LicenseGateProps {
  license: LicenseStatus | null
  onRefresh: () => void
  refreshing: boolean
  onLogin?: () => void
  loginPending?: boolean
  error?: string | null
}

const TITLES: Record<string, string> = {
  not_licensed: 'Sua conta não tem licença',
  suspended: 'Licença suspensa',
  expired: 'Licença expirada',
  device_limit_reached: 'Limite de dispositivos atingido',
  no_identity: 'Entre com sua conta Google',
  offline: 'Não foi possível validar a licença',
  not_configured: 'Verificação de licença indisponível'
}

const DESCRIPTIONS: Record<string, string> = {
  not_licensed:
    'Esta conta Google ainda não foi autorizada a usar o Gemini Desktop. Peça ao administrador para cadastrar seu e-mail no painel de licenças.',
  suspended:
    'O acesso desta conta foi suspenso. Entre em contato com o administrador para reativar a licença.',
  expired:
    'A licença desta conta expirou. Solicite a renovação ao administrador para continuar usando o aplicativo.',
  device_limit_reached:
    'Esta conta já atingiu o número máximo de dispositivos autorizados. Peça ao administrador para remover um dispositivo antigo ou ampliar o limite no painel.',
  no_identity:
    'O agente ainda não está conectado a uma conta Google. Faça login para que possamos verificar sua licença.',
  offline:
    'Não conseguimos contatar o servidor de licenças. Verifique sua conexão e tente novamente.',
  not_configured:
    'Este aplicativo não está configurado para verificar licenças. Atualize para a versão oficial ou fale com o suporte.'
}

/**
 * Tela bloqueante exibida quando a licença da conta Google não permite o uso.
 * Segue o layout centralizado dos modais do app (620px, overlay fixo).
 */
export const LicenseGate: React.FC<LicenseGateProps> = ({
  license,
  onRefresh,
  refreshing,
  onLogin,
  loginPending = false,
  error
}) => {
  const reason = license?.reason || 'not_licensed'
  const title = TITLES[reason] || TITLES.not_licensed
  const description = DESCRIPTIONS[reason] || DESCRIPTIONS.not_licensed
  const showLogin = reason === 'no_identity' || reason === 'not_licensed'
  const detail = error || license?.error

  return (
    <div
      style={{
        position: 'fixed',
        inset: 0,
        backgroundColor: 'var(--bg-app)',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        padding: 24,
        zIndex: 1200
      }}
    >
      <div
        style={{
          width: '100%',
          maxWidth: 520,
          backgroundColor: 'var(--bg-panel)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 16,
          padding: '32px 30px',
          boxShadow: 'var(--shadow-lg, 0 24px 60px rgba(0,0,0,0.28))'
        }}
      >
        <div
          style={{
            width: 52,
            height: 52,
            borderRadius: 14,
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            backgroundColor: 'rgba(197, 34, 31, 0.10)',
            color: '#c5221f',
            fontSize: 26,
            marginBottom: 18
          }}
          aria-hidden
        >
          ⚠
        </div>

        <h2 style={{ fontSize: 20, fontWeight: 600, margin: 0, color: 'var(--text-primary)' }}>{title}</h2>

        <p style={{ marginTop: 10, fontSize: 14, lineHeight: 1.6, color: 'var(--text-secondary)' }}>{description}</p>

        {license?.email && (
          <div
            style={{
              marginTop: 16,
              padding: '10px 12px',
              borderRadius: 10,
              backgroundColor: 'var(--bg-subtle, rgba(127,127,127,0.08))',
              fontSize: 13,
              color: 'var(--text-secondary)'
            }}
          >
            Conta detectada: <strong style={{ color: 'var(--text-primary)' }}>{license.email}</strong>
            {reason === 'device_limit_reached' && license.maxDevices ? (
              <div style={{ marginTop: 4 }}>
                Dispositivos em uso:{' '}
                <strong style={{ color: 'var(--text-primary)' }}>
                  {license.devicesUsed ?? license.maxDevices} de {license.maxDevices}
                </strong>
                {license.deviceName ? ` · Este dispositivo: ${license.deviceName}` : ''}
              </div>
            ) : null}
          </div>
        )}

        {detail && (
          <div
            style={{
              marginTop: 12,
              fontSize: 12,
              color: 'var(--text-muted)',
              wordBreak: 'break-word'
            }}
          >
            {detail}
          </div>
        )}

        <div style={{ display: 'flex', gap: 10, marginTop: 24, flexWrap: 'wrap' }}>
          <button
            onClick={onRefresh}
            disabled={refreshing}
            style={{
              flex: '1 1 160px',
              padding: '10px 16px',
              borderRadius: 10,
              border: 'none',
              backgroundColor: 'var(--accent)',
              color: '#fff',
              fontSize: 14,
              fontWeight: 600,
              cursor: refreshing ? 'default' : 'pointer',
              opacity: refreshing ? 0.7 : 1
            }}
          >
            {refreshing ? 'Verificando…' : 'Verificar novamente'}
          </button>

          {showLogin && onLogin && (
            <button
              onClick={onLogin}
              disabled={loginPending}
              style={{
                flex: '1 1 160px',
                padding: '10px 16px',
                borderRadius: 10,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'transparent',
                color: 'var(--text-primary)',
                fontSize: 14,
                fontWeight: 600,
                cursor: loginPending ? 'default' : 'pointer',
                opacity: loginPending ? 0.7 : 1
              }}
            >
              {loginPending ? 'Abrindo login…' : 'Entrar com Google'}
            </button>
          )}
        </div>
      </div>
    </div>
  )
}
