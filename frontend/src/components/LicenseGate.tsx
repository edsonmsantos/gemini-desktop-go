import React, { useEffect, useState } from 'react'
import { LicenseStatus } from '../types'

interface LicenseGateProps {
  license: LicenseStatus | null
  onRefresh: () => void
  refreshing: boolean
  onActivate?: (email: string, activationCode: string) => Promise<void> | void
  onLogin?: () => void
  loginPending?: boolean
  error?: string | null
}

const TITLES: Record<string, string> = {
  not_licensed: 'Sua conta não tem licença',
  suspended: 'Licença suspensa',
  expired: 'Licença expirada',
  device_limit_reached: 'Limite de dispositivos atingido',
  no_identity: 'Ative sua licença',
  invalid_token: 'Revalide sua conta ou use seu código',
  expired_token: 'Sessão Google expirada',
  invalid_activation_code: 'Código de ativação inválido',
  account_mismatch: 'E-mail diferente da conta Google',
  offline: 'Não foi possível validar a licença',
  not_configured: 'Verificação de licença indisponível'
}

const DESCRIPTIONS: Record<string, string> = {
  not_licensed:
    'Esta conta ainda não foi autorizada a usar o Gemini Desktop. Peça ao administrador para cadastrar seu e-mail no painel de licenças.',
  suspended:
    'O acesso desta conta foi suspenso. Entre em contato com o administrador para reativar a licença.',
  expired:
    'A licença desta conta expirou. Solicite a renovação ao administrador para continuar usando o aplicativo.',
  device_limit_reached:
    'Esta conta já atingiu o número máximo de dispositivos autorizados. Peça ao administrador para remover um dispositivo antigo ou ampliar o limite no painel.',
  no_identity:
    'Informe o e-mail e o código de ativação gerados pelo administrador, ou faça login com sua conta Google caso utilize o Gemini.',
  invalid_token:
    'Não foi possível validar sua conta Google automaticamente. Faça login novamente ou informe seu e-mail e código de ativação.',
  expired_token:
    'Sua sessão Google expirou. Entre novamente com sua conta Google ou informe seu e-mail e código de ativação.',
  invalid_activation_code:
    'O e-mail ou código de ativação não confere com nenhuma licença ativa no servidor.',
  account_mismatch:
    'Ao utilizar o Gemini/Agy, o e-mail da licença deve ser o mesmo da conta Google conectada no agente.',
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
  onActivate,
  onLogin,
  loginPending = false,
  error
}) => {
  const [emailInput, setEmailInput] = useState(license?.email || '')
  const [codeInput, setCodeInput] = useState('')
  const [activating, setActivating] = useState(false)

  useEffect(() => {
    if (license?.email && !emailInput) {
      setEmailInput(license.email)
    }
  }, [license?.email, emailInput])

  const reason = license?.reason || 'not_licensed'
  const title = TITLES[reason] || TITLES.not_licensed
  const description = DESCRIPTIONS[reason] || DESCRIPTIONS.not_licensed
  const showLogin =
    reason === 'no_identity' ||
    reason === 'not_licensed' ||
    reason === 'invalid_token' ||
    reason === 'expired_token' ||
    reason === 'account_mismatch'
  const showActivationForm =
    Boolean(onActivate) &&
    (reason === 'no_identity' ||
      reason === 'not_licensed' ||
      reason === 'invalid_token' ||
      reason === 'expired_token' ||
      reason === 'invalid_activation_code' ||
      reason === 'account_mismatch')
  const detail = error || license?.error

  const handleActivateSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!onActivate || !emailInput.trim() || activating) return
    setActivating(true)
    try {
      await onActivate(emailInput.trim(), codeInput.trim())
    } finally {
      setActivating(false)
    }
  }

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

        {showActivationForm && (
          <form onSubmit={handleActivateSubmit} style={{ marginTop: 18, display: 'flex', flexDirection: 'column', gap: 10 }}>
            <input
              type="email"
              required
              value={emailInput}
              onChange={(e) => setEmailInput(e.target.value)}
              placeholder="E-mail da licença (ex.: nome@gmail.com)"
              style={{
                width: '100%',
                padding: '10px 12px',
                borderRadius: 10,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-app)',
                color: 'var(--text-primary)',
                fontSize: 13
              }}
            />
            <input
              type="text"
              value={codeInput}
              onChange={(e) => setCodeInput(e.target.value.toUpperCase())}
              placeholder="Código de ativação (ex.: GMD-XXXX-XXXX-XXXX)"
              style={{
                width: '100%',
                padding: '10px 12px',
                borderRadius: 10,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-app)',
                color: 'var(--text-primary)',
                fontSize: 13,
                fontFamily: 'monospace'
              }}
            />
            <button
              type="submit"
              disabled={activating || !emailInput.trim()}
              style={{
                padding: '10px 16px',
                borderRadius: 10,
                border: 'none',
                backgroundColor: 'var(--accent)',
                color: '#fff',
                fontSize: 14,
                fontWeight: 600,
                cursor: activating ? 'default' : 'pointer',
                opacity: activating ? 0.7 : 1
              }}
            >
              {activating ? 'Validando na nuvem…' : 'Ativar licença'}
            </button>
          </form>
        )}

        <div style={{ display: 'flex', gap: 10, marginTop: 18, flexWrap: 'wrap' }}>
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
