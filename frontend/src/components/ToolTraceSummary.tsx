import React, { useMemo, useState } from 'react'
import { ChevronDownIcon, ToolIcon } from './icons'
import { ThinkingBlock } from './ThinkingBlock'
import { ToolCallGroup, groupToolCalls } from './ToolCallGroup'
import { Message, ToolCall } from '../types'

interface ToolTraceSummaryProps {
  messages: Message[]
}

/** Formata a duração do turno: "Ns" abaixo de 1 min, "Nm Xs" acima. */
function formatDuration(ms: number): string {
  const total = Math.round(ms / 1000)
  if (total < 60) return `${total}s`
  return `${Math.floor(total / 60)}m ${total % 60}s`
}

/**
 * ToolTraceSummary: resume a execução do agente (tool calls + raciocínio) de um
 * turno já concluído em uma linha discreta (estilo DisclosureRow do harness).
 * O progresso ao vivo continua sendo renderizado separadamente pelo ChatView.
 */
export const ToolTraceSummary: React.FC<ToolTraceSummaryProps> = ({ messages }) => {
  const [open, setOpen] = useState(false)
  const [isHovered, setIsHovered] = useState(false)

  const { groups, thoughts, toolCount, durationMs } = useMemo(() => {
    const calls: ToolCall[] = []
    const thoughts: Message[] = []
    for (const m of messages) {
      if (m.role === 'thought') {
        thoughts.push(m)
        continue
      }
      if (m.role !== 'tool_call') continue
      try {
        const parsed = JSON.parse(m.meta || '')
        if (parsed && typeof parsed === 'object') {
          const callId = parsed.id || parsed.toolCallId || `msg-${m.id || m.seq}`
          calls.push({ ...parsed, id: String(callId) } as ToolCall)
        }
      } catch {
        // ignora metadados inválidos
      }
    }
    // Duração do turno = timestamp da última mensagem - timestamp da primeira
    const first = messages[0]
    const last = messages[messages.length - 1]
    const span = first && last ? last.createdAt - first.createdAt : 0
    return {
      groups: groupToolCalls(calls),
      thoughts,
      toolCount: calls.length,
      durationMs: Number.isFinite(span) ? Math.max(0, span) : 0
    }
  }, [messages])

  if (groups.length === 0 && thoughts.length === 0) return null

  const showDuration = durationMs >= 1000
  const summary =
    `${toolCount} ferramenta${toolCount === 1 ? '' : 's'}` +
    (thoughts.length > 0 ? ' · raciocínio' : '') +
    (showDuration ? ` · ${formatDuration(durationMs)}` : '')

  return (
    <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start' }}>
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        onMouseEnter={() => setIsHovered(true)}
        onMouseLeave={() => setIsHovered(false)}
        title="Execução do agente (clique para detalhes)"
        style={{
          height: 24,
          display: 'flex',
          alignItems: 'center',
          gap: 8,
          padding: '0 2px',
          margin: '4px 0',
          background: 'transparent',
          border: 'none',
          cursor: 'pointer',
          fontFamily: 'var(--font-mono)',
          fontSize: 12,
          fontVariantNumeric: 'tabular-nums',
          color: isHovered ? 'var(--text-secondary)' : 'var(--text-muted)',
          transition: 'color 0.15s'
        }}
      >
        <ToolIcon size={13} color="var(--text-muted)" />
        <span>{summary}</span>
        <span
          style={{
            display: 'flex',
            alignItems: 'center',
            opacity: isHovered ? 1 : 0,
            transition: 'opacity 0.15s',
            transform: open ? 'rotate(180deg)' : 'none'
          }}
        >
          <ChevronDownIcon size={12} />
        </span>
      </button>

      {open && (
        <div
          style={{
            marginTop: 6,
            maxWidth: 720,
            width: '100%',
            borderRadius: 'var(--radius-md)',
            backgroundColor: 'var(--bg-modal)',
            border: '1px solid var(--border-card)',
            boxShadow: 'var(--shadow-panel)',
            padding: 12,
            display: 'flex',
            flexDirection: 'column',
            gap: 8
          }}
        >
          {groups.map((g, gi) => (
            <ToolCallGroup key={g.calls[0]?.id || `trace-grp-${gi}`} family={g.family} calls={g.calls} />
          ))}
          {thoughts.map((t) => (
            <ThinkingBlock key={t.id || `thought-${t.seq}`} thinking={t.content} />
          ))}
        </div>
      )}
    </div>
  )
}
