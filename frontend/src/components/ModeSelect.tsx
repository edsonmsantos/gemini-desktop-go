import React, { useState, useRef, useEffect } from 'react'
import { ChevronDownIcon } from './icons'
import { ModesInfo } from '../types'

interface ModeSelectProps {
  modes?: ModesInfo | null
  selectedModeId?: string
  onSelectMode: (modeId: string) => void
  disabled?: boolean
}

// Rótulos amigáveis para os modos do agente, priorizando a ideia de
// "tipo de execução" (perguntar sempre vs. acesso completo).
const MODE_LABELS: Record<string, { title: string; desc: string }> = {
  default: {
    title: 'Perguntar sempre',
    desc: 'Pede autorização antes de editar arquivos e rodar comandos.'
  },
  auto: {
    title: 'Acesso completo',
    desc: 'Aprova edições e comandos seguros; pergunta antes de ações irreversíveis.'
  },
  'accept-edits': {
    title: 'Aceitar edições',
    desc: 'Aprova edições de arquivo automaticamente; comandos pedem permissão.'
  },
  plan: {
    title: 'Planejar',
    desc: 'Planeja antes de executar a tarefa.'
  }
}

const modeLabel = (id?: string, fallbackName?: string) => {
  if (id && MODE_LABELS[id]) return MODE_LABELS[id].title
  return fallbackName || id || 'Modo'
}

const modeDescription = (id?: string, fallbackDesc?: string) => {
  if (id && MODE_LABELS[id]) return MODE_LABELS[id].desc
  return fallbackDesc || ''
}

export const ModeSelect: React.FC<ModeSelectProps> = ({
  modes,
  selectedModeId,
  onSelectMode,
  disabled
}) => {
  const [isOpen, setIsOpen] = useState(false)
  const containerRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const handleOutsideClick = (event: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(event.target as Node)) {
        setIsOpen(false)
      }
    }
    document.addEventListener('mousedown', handleOutsideClick)
    return () => document.removeEventListener('mousedown', handleOutsideClick)
  }, [])

  const available = modes?.availableModes || modes?.available || []
  if (!modes || available.length === 0) {
    return null
  }

  const activeId = selectedModeId || modes.currentModeId || modes.current
  const currentMode = available.find((m) => m.id === activeId) || available[0]
  const displayName = modeLabel(currentMode?.id, currentMode?.name)

  return (
    <div ref={containerRef} style={{ position: 'relative', display: 'inline-block' }}>
      <button
        onClick={() => !disabled && setIsOpen(!isOpen)}
        disabled={disabled}
        title={modeDescription(currentMode?.id, currentMode?.description) || displayName}
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 6,
          height: 28,
          padding: '0 12px',
          borderRadius: 16,
          backgroundColor: isOpen ? 'var(--bg-pill-hover)' : 'transparent',
          color: 'var(--text-secondary)',
          fontSize: 13,
          fontWeight: 500,
          cursor: disabled ? 'not-allowed' : 'pointer',
          transition: 'background 0.15s, color 0.15s'
        }}
        onMouseEnter={(e) => {
          if (!disabled) e.currentTarget.style.color = 'var(--text-primary)'
        }}
        onMouseLeave={(e) => {
          if (!disabled) e.currentTarget.style.color = 'var(--text-secondary)'
        }}
      >
        <span>{displayName}</span>
        <ChevronDownIcon size={14} />
      </button>

      {isOpen && (
        <div
          style={{
            position: 'absolute',
            bottom: '100%',
            left: 0,
            marginBottom: 8,
            minWidth: 220,
            maxWidth: 320,
            backgroundColor: 'var(--bg-dropdown)',
            borderRadius: 'var(--radius-md)',
            border: '1px solid var(--border-card)',
            boxShadow: 'var(--shadow-dropdown)',
            padding: 4,
            zIndex: 1000,
            display: 'flex',
            flexDirection: 'column',
            gap: 2
          }}
        >
          {available.map((mode) => {
            const isSelected = mode.id === currentMode?.id
            return (
              <button
                key={mode.id}
                title={modeDescription(mode.id, mode.description) || mode.name}
                onClick={() => {
                  onSelectMode(mode.id)
                  setIsOpen(false)
                }}
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  alignItems: 'flex-start',
                  padding: '8px 12px',
                  borderRadius: 8,
                  backgroundColor: isSelected ? 'var(--bg-sidebar-active)' : 'transparent',
                  color: isSelected ? 'var(--text-primary)' : 'var(--text-secondary)',
                  textAlign: 'left',
                  width: '100%',
                  cursor: 'pointer',
                  transition: 'background 0.1s'
                }}
                onMouseEnter={(e) => {
                  if (!isSelected) e.currentTarget.style.backgroundColor = 'var(--bg-sidebar-hover)'
                }}
                onMouseLeave={(e) => {
                  if (!isSelected) e.currentTarget.style.backgroundColor = 'transparent'
                }}
              >
                <span style={{ fontSize: 13, fontWeight: isSelected ? 600 : 500 }}>
                  {modeLabel(mode.id, mode.name)}
                </span>
                {modeDescription(mode.id, mode.description) && (
                  <span
                    style={{
                      fontSize: 11,
                      color: 'var(--text-muted)',
                      marginTop: 2,
                      lineHeight: 1.3
                    }}
                  >
                    {modeDescription(mode.id, mode.description)}
                  </span>
                )}
              </button>
            )
          })}
        </div>
      )}
    </div>
  )
}
