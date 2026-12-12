import React from 'react'

interface StatusBadgeProps {
  status: string
  /** Anima o dot (estado "em execução") via classe .pulsing. */
  pulse?: boolean
}

interface StatusEntry {
  label: string
  color: string
}

// Fonte única de verdade dos status de ferramenta (pt-BR).
const STATUS_MAP: Record<string, StatusEntry> = {
  pending: { label: 'Pendente', color: 'var(--status-pending)' },
  in_progress: { label: 'Em execução…', color: 'var(--status-progress)' },
  completed: { label: 'Concluído', color: 'var(--status-completed)' },
  failed: { label: 'Falhou', color: 'var(--status-failed)' },
  interrupted: { label: 'Interrompido', color: 'var(--warning)' }
}

function capitalize(value: string): string {
  if (!value) return ''
  return value.charAt(0).toUpperCase() + value.slice(1)
}

/**
 * StatusBadge: dot colorido + rótulo em pt-BR. Substitui as duplicatas
 * getStatusColor/getStatusLabel dos cards de ferramenta.
 */
export const StatusBadge: React.FC<StatusBadgeProps> = ({ status, pulse }) => {
  const entry = STATUS_MAP[status]
  const dotColor = entry ? entry.color : 'var(--text-muted)'
  const label = entry ? entry.label : capitalize(status || 'desconhecido')

  return (
    <span
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        gap: 6,
        fontSize: 12,
        color: 'var(--text-muted)',
        flexShrink: 0
      }}
    >
      <span
        className={pulse ? 'pulsing' : ''}
        style={{
          width: 8,
          height: 8,
          borderRadius: '50%',
          backgroundColor: dotColor,
          display: 'inline-block',
          flexShrink: 0
        }}
      />
      <span>{label}</span>
    </span>
  )
}
