import React, { useEffect, useRef, useState } from 'react'
import { ContextUsage } from '../types'
import { SpinnerIcon } from './icons'

interface ContextMeterProps {
  usage: ContextUsage | null
  canCompact?: boolean
  onCompact?: () => Promise<void> | void
  disabled?: boolean
}

const RADIUS = 5.5
const CIRCUMFERENCE = 2 * Math.PI * RADIUS

function formatTokens(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0'
  if (n < 1000) return String(Math.round(n))
  if (n < 1_000_000) {
    const v = n / 1000
    return (v >= 100 ? Math.round(v) : Math.round(v * 10) / 10) + 'K'
  }
  const v = n / 1_000_000
  return (v >= 100 ? Math.round(v) : Math.round(v * 10) / 10) + 'M'
}

export const ContextMeter: React.FC<ContextMeterProps> = ({
  usage,
  canCompact = false,
  onCompact,
  disabled = false
}) => {
  const [open, setOpen] = useState(false)
  const [compacting, setCompacting] = useState(false)
  const rootRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    if (!open) return
    const onDocClick = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false)
      }
    }
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false)
    }
    document.addEventListener('mousedown', onDocClick)
    document.addEventListener('keydown', onEsc)
    return () => {
      document.removeEventListener('mousedown', onDocClick)
      document.removeEventListener('keydown', onEsc)
    }
  }, [open])

  if (!usage || usage.contextWindow <= 0) return null

  const percent = Math.min(100, Math.max(0, usage.percent || 0))
  const used = usage.projectedTokens || usage.usedTokens || 0
  const bd = usage.breakdown || { systemTokens: 0, toolsTokens: 0, messageTokens: 0 }
  const bdTotal = bd.systemTokens + bd.toolsTokens + bd.messageTokens

  const ringColor =
    percent >= 80 ? 'var(--status-failed)' : percent >= 60 ? 'var(--warning)' : 'var(--accent-blue)'

  const handleCompactClick = async () => {
    if (!onCompact || compacting) return
    setCompacting(true)
    try {
      await onCompact()
    } finally {
      setCompacting(false)
    }
  }

  return (
    <div ref={rootRef} style={{ position: 'relative', display: 'inline-flex', alignItems: 'center' }}>
      <button
        type="button"
        onClick={() => setOpen((p) => !p)}
        title={`Contexto usado: ${percent.toFixed(1)}% (~${formatTokens(used)} / ${formatTokens(usage.contextWindow)})`}
        style={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: 5,
          padding: '4px 9px',
          borderRadius: 'var(--radius-md)',
          border: '1px solid var(--border-card)',
          backgroundColor: open ? 'var(--bg-pill-hover)' : 'var(--bg-pill)',
          color: 'var(--text-secondary)',
          fontSize: 11,
          fontWeight: 600,
          fontFamily: 'var(--font-mono)',
          cursor: 'pointer',
          height: 28
        }}
      >
        <svg viewBox="0 0 14 14" width="13" height="13" aria-hidden="true">
          <circle
            cx="7"
            cy="7"
            r={RADIUS}
            fill="none"
            stroke="var(--border-card)"
            strokeWidth="2"
          />
          <circle
            cx="7"
            cy="7"
            r={RADIUS}
            fill="none"
            stroke={ringColor}
            strokeWidth="2"
            strokeLinecap="round"
            strokeDasharray={`${(CIRCUMFERENCE * percent) / 100} ${CIRCUMFERENCE}`}
            transform="rotate(-90 7 7)"
          />
        </svg>
        <span>{Math.round(percent)}%</span>
      </button>

      {open && (
        <div
          style={{
            position: 'absolute',
            bottom: 'calc(100% + 8px)',
            left: 0,
            width: 300,
            padding: 14,
            borderRadius: 'var(--radius-md)',
            backgroundColor: 'var(--bg-modal)',
            border: '1px solid var(--border-card)',
            boxShadow: '0 12px 32px rgba(0,0,0,0.45)',
            zIndex: 120,
            display: 'flex',
            flexDirection: 'column',
            gap: 10
          }}
        >
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline' }}>
            <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-primary)' }}>
              Contexto usado ({percent.toFixed(1)}%)
            </span>
            <span style={{ fontSize: 11, fontFamily: 'var(--font-mono)', color: 'var(--text-muted)' }}>
              ~{formatTokens(used)} / {formatTokens(usage.contextWindow)}
            </span>
          </div>

          {/* Barra segmentada (System / Tools / Messages) */}
          <div
            style={{
              height: 7,
              borderRadius: 99,
              backgroundColor: 'var(--bg-pill)',
              overflow: 'hidden',
              display: 'flex'
            }}
          >
            {bdTotal > 0 ? (
              <>
                {bd.systemTokens > 0 && (
                  <div
                    style={{
                      width: `${(percent * bd.systemTokens) / bdTotal}%`,
                      backgroundColor: 'var(--accent-blue)'
                    }}
                  />
                )}
                {bd.toolsTokens > 0 && (
                  <div
                    style={{
                      width: `${(percent * bd.toolsTokens) / bdTotal}%`,
                      backgroundColor: '#a78bfa'
                    }}
                  />
                )}
                {bd.messageTokens > 0 && (
                  <div
                    style={{
                      width: `${(percent * bd.messageTokens) / bdTotal}%`,
                      backgroundColor: 'var(--success)'
                    }}
                  />
                )}
              </>
            ) : (
              <div style={{ width: `${percent}%`, backgroundColor: ringColor }} />
            )}
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 11, color: 'var(--text-secondary)' }}>
            <div style={{ display: 'flex', justifyContent: 'space-between' }}>
              <span>● Prompt & Instruções</span>
              <span style={{ fontFamily: 'var(--font-mono)' }}>~{formatTokens(bd.systemTokens)}</span>
            </div>
            <div style={{ display: 'flex', justifyContent: 'space-between' }}>
              <span>● Ferramentas & MCP</span>
              <span style={{ fontFamily: 'var(--font-mono)' }}>~{formatTokens(bd.toolsTokens)}</span>
            </div>
            <div style={{ display: 'flex', justifyContent: 'space-between' }}>
              <span>● Mensagens</span>
              <span style={{ fontFamily: 'var(--font-mono)' }}>~{formatTokens(bd.messageTokens)}</span>
            </div>
          </div>

          {usage.usage && usage.usage.steps > 0 && (
            <div
              style={{
                borderTop: '1px solid var(--border-subtle)',
                paddingTop: 8,
                display: 'grid',
                gridTemplateColumns: '1fr 1fr',
                gap: '4px 10px',
                fontSize: 11,
                color: 'var(--text-muted)'
              }}
            >
              <span>Entrada: {formatTokens(usage.usage.uncachedInputTokens)}</span>
              <span>Cache hit: {formatTokens(usage.usage.cacheReadTokens)}</span>
              <span>Saída: {formatTokens(usage.usage.outputTokens)}</span>
              <span>Passos: {usage.usage.steps}</span>
            </div>
          )}

          {canCompact && onCompact && (
            <button
              type="button"
              disabled={disabled || compacting}
              onClick={handleCompactClick}
              style={{
                marginTop: 2,
                padding: '7px 10px',
                borderRadius: 8,
                border: '1px solid var(--border-card)',
                backgroundColor: 'var(--bg-pill)',
                color: 'var(--text-primary)',
                fontSize: 12,
                fontWeight: 500,
                cursor: disabled || compacting ? 'not-allowed' : 'pointer',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
                gap: 6,
                opacity: disabled ? 0.6 : 1
              }}
            >
              {compacting && <SpinnerIcon size={12} />}
              {compacting ? 'Compactando...' : 'Compactar contexto (/compact)'}
            </button>
          )}
        </div>
      )}
    </div>
  )
}
