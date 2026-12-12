import React, { useEffect, useRef, useState } from 'react'
import { BrainIcon, ChevronRightIcon } from './icons'

interface ThinkingBlockProps {
  thinking: string
  isStreaming?: boolean
}

/** Mantém apenas linhas não vazias, como o resumo em linha do ZCode. */
function nonEmptyLines(text: string): string[] {
  return text.split('\n').map((l) => l.trim()).filter((l) => l.length > 0)
}

function formatDuration(ms: number): string {
  const total = Math.max(0, Math.round(ms / 1000))
  if (total < 60) return `${total}s`
  return `${Math.floor(total / 60)}m ${total % 60}s`
}

/**
 * Bloco de raciocínio com resumo em linha (inspirado no ZCode):
 * - colapsado mostra `Pensando · <última linha>` durante o streaming;
 * - ao terminar mostra `Raciocínio · <duração>`;
 * - a linha do resumo tem um leve deslize vertical quando chega uma nova linha;
 * - expandido mostra o texto completo com fade nas bordas quando há scroll.
 */
export const ThinkingBlock: React.FC<ThinkingBlockProps> = ({ thinking, isStreaming }) => {
  const [isOpen, setIsOpen] = useState(false)
  const [isHovered, setIsHovered] = useState(false)
  const [now, setNow] = useState<number>(Date.now())
  const startRef = useRef<number>(Date.now())
  const wasStreamingRef = useRef(false)
  const bodyRef = useRef<HTMLDivElement>(null)
  const [edge, setEdge] = useState<{ top: boolean; bottom: boolean }>({ top: false, bottom: false })

  // Reinicia o relógio apenas na transição ocioso → streaming.
  useEffect(() => {
    if (isStreaming && !wasStreamingRef.current) {
      startRef.current = Date.now()
    }
    wasStreamingRef.current = !!isStreaming
  }, [isStreaming])

  useEffect(() => {
    if (!isStreaming) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [isStreaming])

  const lines = nonEmptyLines(thinking)
  const summary = isStreaming ? lines[lines.length - 1] || '' : ''
  const duration = formatDuration((isStreaming ? now : Date.now()) - startRef.current)
  const label = isStreaming ? 'Pensando' : 'Raciocínio'

  // Atualiza as máscaras de borda quando o conteúdo expandido rola.
  const updateEdges = () => {
    const el = bodyRef.current
    if (!el) return
    const canScroll = el.scrollHeight > el.clientHeight + 1
    if (!canScroll) {
      setEdge({ top: false, bottom: false })
      return
    }
    setEdge({
      top: el.scrollTop > 2,
      bottom: el.scrollTop + el.clientHeight < el.scrollHeight - 2
    })
  }

  useEffect(() => {
    if (!isOpen) return
    updateEdges()
  }, [isOpen, thinking])

  if (!thinking.trim()) return null

  // Máscaras de fade usam --bg-app (e não #000 literal): no tema claro o
  // gradiente precisa partir da cor de fundo real para não manchar a borda.
  const mask =
    edge.top && edge.bottom
      ? 'linear-gradient(to bottom, transparent, var(--bg-app) 24px, var(--bg-app) calc(100% - 24px), transparent)'
      : edge.top
        ? 'linear-gradient(to bottom, transparent, var(--bg-app) 24px)'
        : edge.bottom
          ? 'linear-gradient(to top, transparent, var(--bg-app) 24px)'
          : 'none'

  return (
    <div
      onMouseEnter={() => setIsHovered(true)}
      onMouseLeave={() => setIsHovered(false)}
      style={{
        margin: '8px 0',
        borderRadius: 'var(--radius-md)',
        border: '1px solid var(--border-card)',
        backgroundColor: 'var(--bg-card)',
        overflow: 'hidden',
        flexShrink: 0
      }}
    >
      <button
        type="button"
        onClick={() => setIsOpen(!isOpen)}
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 8,
          width: '100%',
          padding: '10px 14px',
          color: 'var(--text-muted)',
          fontSize: 13,
          fontWeight: 600,
          fontStyle: 'italic',
          textAlign: 'left',
          minWidth: 0
        }}
      >
        <span
          style={{
            transform: isOpen ? 'rotate(90deg)' : 'none',
            transition: 'transform 0.15s',
            display: 'flex',
            alignItems: 'center',
            flexShrink: 0
          }}
        >
          <ChevronRightIcon size={14} />
        </span>
        <BrainIcon size={16} color="var(--accent-blue)" />
        <span
          style={{
            flexShrink: 0,
            color: isHovered ? 'var(--text-primary)' : 'var(--text-secondary)',
            transition: 'color 0.15s'
          }}
        >
          {label}
        </span>
        {isStreaming && summary ? (
          <span style={{ color: 'var(--text-muted)', minWidth: 0, display: 'flex', alignItems: 'center', gap: 6, overflow: 'hidden' }}>
            <span style={{ opacity: 0.6, flexShrink: 0 }}>·</span>
            <span
              key={summary}
              style={{
                overflow: 'hidden',
                whiteSpace: 'nowrap',
                textOverflow: 'ellipsis',
                animation: 'thinking-line-in 0.25s ease-out',
                minWidth: 0
              }}
            >
              {summary}
            </span>
          </span>
        ) : (
          <span style={{ color: 'var(--text-muted)', fontSize: 12, fontStyle: 'normal' }}>· {duration}</span>
        )}
      </button>

      {isOpen && (
        <div
          ref={bodyRef}
          onScroll={updateEdges}
          className="selectable"
          style={{
            maxHeight: 320,
            overflowY: 'auto',
            padding: '10px 14px',
            borderTop: '1px solid var(--border-subtle)',
            fontSize: 13,
            lineHeight: 1.5,
            color: 'var(--text-secondary)',
            fontStyle: 'italic',
            whiteSpace: 'pre-wrap',
            WebkitMaskImage: mask,
            maskImage: mask
          }}
        >
          {thinking}
        </div>
      )}
    </div>
  )
}
