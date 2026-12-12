import React from 'react'
import { openArtifactFolder } from '../api'

interface PathifiedTextProps {
  text: string
  className?: string
}

// Caminhos absolutos que devem virar atalhos clicáveis (abrem no gerenciador de arquivos).
const ABSOLUTE_PATH_RE = /\/(?:home|tmp|Users|var)\/[^\s<>"']*/g

// Pontuação final que costuma acompanhar o caminho no texto ("/tmp/x.log)" etc.).
const TRAILING_PUNCT_RE = /[.,;:)]+$/

const MIN_OPENABLE_LENGTH = 4

// dirname devolve o caminho até a última '/' (a pasta que contém o arquivo).
const dirname = (path: string): string => {
  const idx = path.lastIndexOf('/')
  return idx > 0 ? path.slice(0, idx) : path
}

// Heurística: termina em '/' ou o último segmento não tem extensão => pasta.
const looksLikeDirectory = (path: string): boolean => {
  if (path.endsWith('/')) return true
  const base = path.slice(path.lastIndexOf('/') + 1)
  return !base.includes('.')
}

const linkStyle: React.CSSProperties = {
  cursor: 'pointer',
  color: 'var(--accent-blue)',
  fontFamily: 'var(--font-mono)',
  textDecoration: 'underline dotted'
}

export const PathifiedText: React.FC<PathifiedTextProps> = ({ text, className }) => {
  const handleClick = (event: React.MouseEvent, path: string, isDir: boolean) => {
    event.stopPropagation()
    if (path.length < MIN_OPENABLE_LENGTH) return
    void openArtifactFolder(isDir ? path : dirname(path))
  }

  const nodes: React.ReactNode[] = []
  let cursor = 0

  for (const match of text.matchAll(ABSOLUTE_PATH_RE)) {
    const start = match.index ?? 0
    const raw = match[0]

    if (start > cursor) nodes.push(text.slice(cursor, start))

    const path = raw.replace(TRAILING_PUNCT_RE, '')
    const trailing = raw.slice(path.length)
    const isDir = looksLikeDirectory(path)

    if (path.length >= MIN_OPENABLE_LENGTH) {
      nodes.push(
        <span
          key={`path-${start}`}
          role="button"
          tabIndex={0}
          title={isDir ? 'Abrir pasta no sistema' : 'Abrir pasta do arquivo'}
          style={linkStyle}
          onClick={(event) => handleClick(event, path, isDir)}
        >
          {path}
        </span>
      )
    } else {
      nodes.push(path)
    }

    if (trailing) nodes.push(trailing)
    cursor = start + raw.length
  }

  if (cursor < text.length) nodes.push(text.slice(cursor))

  return (
    <span className={className} style={{ whiteSpace: 'pre-wrap' }}>
      {nodes.length > 0 ? nodes : text}
    </span>
  )
}
