import React, { useMemo } from 'react'
import { ToolCall } from '../types'

interface LiveActivityRowProps {
  thought: string
  activeToolCalls: ToolCall[]
}

interface Activity {
  /** Texto principal (verbete) da linha. */
  verb: string
  /** Complemento secundário, exibido em itálico apagado (apenas em "thinking"). */
  detail: string
  /** Em andamento: dot pulsante + label com shimmer. */
  active: boolean
}

const THOUGHT_MAX_CHARS = 80
const TOOL_MAX_CHARS = 60

/** Corta o texto no limite e finaliza com reticências (total <= max). */
function truncate(text: string, max: number): string {
  const t = (text || '').trim()
  if (t.length <= max) return t
  return `${t.slice(0, max - 1).trimEnd()}…`
}

/**
 * Deriva o que mostrar na linha de atividade ao vivo: ferramenta em andamento
 * tem prioridade; senão, o raciocínio em streaming; senão, o tool call mais
 * recente (janela de conclusão).
 */
function deriveActivity(thought: string, activeToolCalls: ToolCall[]): Activity | null {
  if (activeToolCalls.length > 0) {
    const inProgressIdx = activeToolCalls.findIndex((c) => c.status === 'in_progress')

    // Janela breve entre o último tool call e o fim do turno: nada mais executando.
    if (inProgressIdx === -1 && activeToolCalls.every((c) => c.status === 'completed')) {
      return { verb: 'Concluindo tarefas…', detail: '', active: false }
    }

    const idx = inProgressIdx === -1 ? activeToolCalls.length - 1 : inProgressIdx
    const call = activeToolCalls[idx]
    const name = truncate(call?.title || call?.name || 'ferramenta', TOOL_MAX_CHARS)
    const remaining = activeToolCalls.length - idx - 1

    return {
      verb: `Executando: ${name}${remaining > 0 ? ` · +${remaining}` : ''}`,
      detail: '',
      active: inProgressIdx !== -1
    }
  }

  if (thought && thought.trim()) {
    const lastLine = thought.trim().split('\n').filter(Boolean).pop() || ''
    return {
      verb: 'Pensando',
      detail: truncate(lastLine, THOUGHT_MAX_CHARS),
      active: true
    }
  }

  return null
}

/**
 * LiveActivityRow: linha compacta (não é card) que substitui os blocos
 * completos de raciocínio/tool calls durante um turno ao vivo — no padrão
 * "harness": um único indicador discreto de que o chat está pensando/executando.
 * Sem botões, sem expansão, sem interação.
 */
export const LiveActivityRow: React.FC<LiveActivityRowProps> = ({ thought, activeToolCalls }) => {
  const activity = useMemo(() => deriveActivity(thought, activeToolCalls), [thought, activeToolCalls])

  if (!activity) return null

  return (
    <div
      role="status"
      aria-live="polite"
      style={{
        display: 'flex',
        alignItems: 'center',
        gap: 8,
        padding: '2px 0',
        margin: '8px 0 12px 0',
        fontSize: 12,
        color: 'var(--text-muted)'
      }}
    >
      <span
        aria-hidden="true"
        className={activity.active ? 'pulsing' : ''}
        style={{
          width: 8,
          height: 8,
          borderRadius: '50%',
          backgroundColor: activity.active ? 'var(--status-progress)' : 'var(--status-completed)',
          display: 'inline-block',
          flexShrink: 0
        }}
      />
      <span
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 6,
          minWidth: 0,
          maxWidth: '100%',
          overflow: 'hidden',
          whiteSpace: 'nowrap'
        }}
      >
        <span
          className={activity.active ? 'text-shimmer' : ''}
          style={{
            minWidth: 0,
            overflow: 'hidden',
            textOverflow: 'ellipsis',
            whiteSpace: 'nowrap'
          }}
        >
          {activity.verb}
        </span>
        {activity.detail && (
          <span
            style={{
              color: 'var(--text-muted)',
              fontStyle: 'italic',
              minWidth: 0,
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap'
            }}
          >
            {activity.detail}
          </span>
        )}
      </span>
    </div>
  )
}
