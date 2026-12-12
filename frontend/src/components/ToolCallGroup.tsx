import React, { useState } from 'react'
import { ChevronRightIcon, SearchIcon, TerminalIcon, ToolIcon } from './icons'
import { ToolCall } from '../types'
import { ToolCallCard } from './ToolCallCard'

type ToolFamily = 'edit' | 'read' | 'execute' | 'other'

/** Classifica a tool call em uma família de renderização. */
export function toolFamily(tc: ToolCall): ToolFamily {
  const kind = (tc.kind || '').toLowerCase()
  const name = (tc.name || '').toLowerCase()
  if (kind === 'edit' || name.includes('write') || name.includes('edit') || name.includes('apply_patch') || name.includes('str_replace')) {
    return 'edit'
  }
  if (kind === 'execute' || kind === 'command' || name === 'bash' || name === 'run_command' || name === 'shell') {
    return 'execute'
  }
  if (kind === 'read' || kind === 'search' || name === 'read' || name === 'grep' || name === 'glob' || name === 'list') {
    return 'read'
  }
  return 'other'
}

const FAMILY_LABEL: Record<ToolFamily, string> = {
  edit: 'Alterações de arquivos',
  execute: 'Comandos',
  read: 'Leitura e busca',
  other: 'Ferramentas'
}

const FAMILY_ICON: Record<ToolFamily, React.ReactNode> = {
  edit: <ToolIcon size={14} />,
  execute: <TerminalIcon size={14} />,
  read: <SearchIcon size={14} />,
  other: <ToolIcon size={14} />
}

interface ToolCallGroupProps {
  family: ToolFamily
  calls: ToolCall[]
}

/**
 * Agrupa tool calls consecutivas da mesma família (edit/execute/read) em um único
 * card colapsável, reduzindo o ruído vertical do modo completo. O estado do pai
 * segue a fase das chamadas: em execução se alguma estiver em progresso.
 */
export const ToolCallGroup: React.FC<ToolCallGroupProps> = ({ family, calls }) => {
  const [open, setOpen] = useState(false)
  const [isHovered, setIsHovered] = useState(false)

  const running = calls.some((c) => c.status === 'in_progress')
  const failed = calls.some((c) => c.status === 'failed')
  const phase = running ? 'em execução' : failed ? 'com falha' : 'concluído'
  const phaseColor = running
    ? 'var(--status-progress)'
    : failed
      ? 'var(--status-failed)'
      : 'var(--status-completed)'

  // Chamada única não se beneficia de agrupamento.
  if (calls.length === 1) {
    return <ToolCallCard toolCall={calls[0]} />
  }

  return (
    <div
      onMouseEnter={() => setIsHovered(true)}
      onMouseLeave={() => setIsHovered(false)}
      style={{
        margin: '10px 0',
        borderRadius: 'var(--radius-md)',
        border: '1px solid var(--border-card)',
        backgroundColor: 'var(--bg-card)',
        overflow: 'hidden',
        flexShrink: 0
      }}
    >
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 10,
          width: '100%',
          padding: '10px 14px',
          border: 'none',
          background: 'none',
          cursor: 'pointer',
          textAlign: 'left'
        }}
      >
        <span
          style={{
            transform: open ? 'rotate(90deg)' : 'none',
            transition: 'transform 0.15s',
            display: 'flex',
            alignItems: 'center',
            color: 'var(--text-muted)',
            flexShrink: 0
          }}
        >
          <ChevronRightIcon size={14} />
        </span>
        <span
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            width: 24,
            height: 24,
            borderRadius: 6,
            backgroundColor: 'var(--bg-pill)',
            color: 'var(--text-secondary)',
            flexShrink: 0
          }}
        >
          {FAMILY_ICON[family]}
        </span>
        <span
          style={{
            fontSize: 13,
            fontWeight: 600,
            color: isHovered ? 'var(--text-primary)' : 'var(--text-secondary)',
            transition: 'color 0.15s'
          }}
        >
          {FAMILY_LABEL[family]}
        </span>
        <span style={{ fontSize: 11.5, color: 'var(--text-muted)' }}>({calls.length})</span>
        <span style={{ flex: 1 }} />
        <span style={{ fontSize: 11, color: phaseColor, fontWeight: 600 }}>{phase}</span>
      </button>

      {open && (
        <div style={{ padding: '0 10px 8px 10px', display: 'flex', flexDirection: 'column', gap: 4 }}>
          {calls.map((c, idx) => (
            <ToolCallCard key={c.id || `tool-${idx}`} toolCall={c} />
          ))}
        </div>
      )}
    </div>
  )
}

/** Agrupa runs consecutivas da mesma família preservando a ordem original. */
export interface ToolGroupItem {
  type: 'group'
  family: ToolFamily
  calls: ToolCall[]
}

export function groupToolCalls(calls: ToolCall[]): ToolGroupItem[] {
  const out: ToolGroupItem[] = []
  for (const tc of calls) {
    const fam = toolFamily(tc)
    const last = out[out.length - 1]
    if (last && last.family === fam && fam !== 'other') {
      last.calls.push(tc)
    } else {
      out.push({ type: 'group', family: fam, calls: [tc] })
    }
  }
  return out
}
