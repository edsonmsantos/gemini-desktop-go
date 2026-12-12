import React, { useCallback, useEffect, useRef, useState } from 'react'
import { fetchStivetecStatus, StivetecQuotaWindow, StivetecUsage } from '../api'

interface PlanUsagePillProps {
  isStreaming?: boolean
}

const REFRESH_MS = 2 * 60 * 1000

function formatTenths(tenths: number): string {
  const value = tenths / 10
  return `${Number.isInteger(value) ? value : value.toFixed(1).replace('.', ',')}%`
}

function formatPercent(usage: StivetecUsage): string {
  const tenths = usage.costPercentTenths ?? Math.round(usage.costPercent * 10)
  return formatTenths(tenths)
}

/** "renova em 1h41" a partir do instante informado pelo gateway. */
function formatResetIn(iso?: string): string {
  if (!iso) return ''
  const ts = Date.parse(iso)
  if (!Number.isFinite(ts)) return ''
  const minutes = Math.ceil((ts - Date.now()) / 60000)
  if (minutes <= 0) return ''
  const hours = Math.floor(minutes / 60)
  const rest = minutes % 60
  const label = hours > 0 ? (rest > 0 ? `${hours}h${String(rest).padStart(2, '0')}` : `${hours}h`) : `${rest} min`
  return `renova em ${label}`
}

function worstWindowTenths(usage: StivetecUsage): number {
  const windows = usage.windows
  if (!windows) return usage.costPercentTenths ?? Math.round(usage.costPercent * 10)
  return Math.max(
    windows.monthly?.percentTenths ?? 0,
    windows.weekly?.percentTenths ?? 0,
    windows.daily?.percentTenths ?? 0
  )
}

export const PlanUsagePill: React.FC<PlanUsagePillProps> = ({ isStreaming = false }) => {
  const [usage, setUsage] = useState<StivetecUsage | null>(null)
  const [plan, setPlan] = useState('')
  const aliveRef = useRef(true)

  const load = useCallback(async () => {
    try {
      const st = await fetchStivetecStatus()
      if (!aliveRef.current) return
      setUsage(st.available && st.usage ? st.usage : null)
      setPlan(st.plan || st.usage?.plan || '')
    } catch {
      if (aliveRef.current) setUsage(null)
    }
  }, [])

  useEffect(() => {
    aliveRef.current = true
    void load()
    const id = window.setInterval(() => void load(), REFRESH_MS)
    return () => {
      aliveRef.current = false
      window.clearInterval(id)
    }
  }, [load])

  // O consumo muda a cada turno: atualiza quando a resposta termina.
  const wasStreamingRef = useRef(false)
  useEffect(() => {
    if (isStreaming) {
      wasStreamingRef.current = true
      return
    }
    if (!wasStreamingRef.current) return
    wasStreamingRef.current = false
    const id = window.setTimeout(() => void load(), 1500)
    return () => window.clearTimeout(id)
  }, [isStreaming, load])

  if (!usage) return null

  const monthlyTenths = usage.costPercentTenths ?? Math.round(usage.costPercent * 10)
  // O limite que bloqueia o turno pode ser o diário, mesmo com o mensal longe
  // do teto: a cor considera a janela mais consumida.
  const worstTenths = worstWindowTenths(usage)
  const color =
    usage.limitReached || worstTenths >= 1000
      ? 'var(--status-failed)'
      : worstTenths >= 800
        ? 'var(--warning)'
        : 'var(--text-muted)'
  const planLabel = plan ? ` ${plan}` : ''

  const tooltipLines: string[] = []
  if (usage.windows) {
    tooltipLines.push(`Cota do plano${planLabel}`)
    const addWindow = (label: string, win?: StivetecQuotaWindow) => {
      if (!win) return
      const reset = win.limitReached ? formatResetIn(win.resetAt) : ''
      tooltipLines.push(`${label}: ${formatTenths(win.percentTenths)}${reset ? ` (${reset})` : ''}`)
    }
    addWindow('Mensal', usage.windows.monthly)
    addWindow('Semanal', usage.windows.weekly)
    addWindow('Diário', usage.windows.daily)
    tooltipLines.push('')
  } else {
    tooltipLines.push(`Plano${planLabel}: ${formatTenths(monthlyTenths)} utilizado neste mês`)
  }
  const meta = [`${usage.tokens.toLocaleString('pt-BR')} tokens`]
  if (usage.requests > 0) meta.push(`${usage.requests} requisições`)
  tooltipLines.push(meta.join(' · '))
  const tooltip = tooltipLines.join('\n')

  return (
    <span
      title={tooltip}
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        gap: 6,
        height: 28,
        padding: '0 10px',
        borderRadius: 'var(--radius-md)',
        backgroundColor: 'var(--bg-pill)',
        border: '1px solid var(--border-card)',
        fontSize: 11,
        fontWeight: 500,
        fontFamily: 'var(--font-mono)',
        color,
        whiteSpace: 'nowrap',
        cursor: 'default'
      }}
    >
      Plano {formatPercent(usage)}
    </span>
  )
}
