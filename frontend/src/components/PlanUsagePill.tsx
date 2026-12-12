import React, { useCallback, useEffect, useRef, useState } from 'react'
import { fetchStivetecStatus, StivetecUsage } from '../api'

interface PlanUsagePillProps {
  isStreaming?: boolean
}

const REFRESH_MS = 2 * 60 * 1000

function formatPercent(usage: StivetecUsage): string {
  const tenths = usage.costPercentTenths ?? Math.round(usage.costPercent * 10)
  const value = tenths / 10
  return `${Number.isInteger(value) ? value : value.toFixed(1).replace('.', ',')}%`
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

  const percent = usage.costPercentTenths ?? Math.round(usage.costPercent * 10)
  const color =
    usage.limitReached || percent >= 1000
      ? 'var(--status-failed)'
      : percent >= 800
        ? 'var(--warning)'
        : 'var(--text-muted)'
  const planLabel = plan ? ` ${plan}` : ''
  const tooltip = [
    `Plano${planLabel}: ${formatPercent(usage)} utilizado neste mês`,
    `${usage.tokens.toLocaleString('pt-BR')} tokens`,
    usage.requests > 0 ? `${usage.requests} requisições` : ''
  ]
    .filter(Boolean)
    .join(' · ')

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
