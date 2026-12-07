import React from 'react'
import { SubagentUpdate } from '../types'
import { CheckIcon, SpinnerIcon } from './icons'

interface SubagentPanelProps {
  subagents: SubagentUpdate[]
}

export const SubagentPanel: React.FC<SubagentPanelProps> = ({ subagents }) => {
  if (!subagents || subagents.length === 0) return null

  return (
    <div
      style={{
        display: 'flex',
        flexWrap: 'wrap',
        gap: 8,
        margin: '8px 0 12px 0'
      }}
    >
      {subagents.map((sub) => {
        const isRunning = sub.status === 'running'
        const isFailed = sub.status === 'failed'
        const borderColor = isFailed
          ? 'var(--status-failed)'
          : isRunning
          ? 'var(--accent-blue)'
          : 'var(--status-completed)'
        return (
          <div
            key={sub.id}
            title={sub.error || sub.summary || sub.description}
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 8,
              padding: '6px 10px',
              borderRadius: 10,
              border: `1px solid ${borderColor}`,
              backgroundColor: 'var(--bg-card)',
              fontSize: 12,
              maxWidth: '100%'
            }}
          >
            {isRunning ? (
              <SpinnerIcon size={13} color="var(--accent-blue)" />
            ) : (
              <CheckIcon size={13} color={isFailed ? 'var(--status-failed)' : 'var(--status-completed)'} />
            )}
            <span style={{ fontWeight: 600, color: 'var(--text-primary)' }}>{sub.name}</span>
            <span style={{ color: 'var(--text-secondary)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', maxWidth: 220 }}>
              {sub.description}
            </span>
            {sub.currentTool && isRunning && (
              <span
                style={{
                  fontFamily: 'var(--font-mono)',
                  fontSize: 11,
                  color: 'var(--accent-blue)',
                  backgroundColor: 'var(--bg-pill)',
                  padding: '1px 6px',
                  borderRadius: 6
                }}
              >
                {sub.currentTool}
              </span>
            )}
          </div>
        )
      })}
    </div>
  )
}
