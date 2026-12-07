import React, { useState, useEffect, useRef, useMemo } from 'react'
import { createPortal } from 'react-dom'
import Markdown, { Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { CodeBlock } from './CodeBlock'
import { CopyIcon, ExternalLinkIcon, FileIcon, FolderIcon } from './icons'
import {
  copyToClipboard,
  fetchOpenWithApps,
  openArtifactFolder,
  openExternalURL,
  openPathWith,
  type OpenWithApp
} from '../api'

interface MarkdownRendererProps {
  content: string
  cwd?: string
}

interface LinkTarget {
  isWeb: boolean
  isLocalFile: boolean
  resolvedPath: string
  displayName: string
}

function resolveLink(href: string | undefined, cwd?: string): LinkTarget {
  if (!href) {
    return { isWeb: false, isLocalFile: false, resolvedPath: '', displayName: '' }
  }
  const trimmed = href.trim()
  if (/^https?:\/\//i.test(trimmed)) {
    return { isWeb: true, isLocalFile: false, resolvedPath: trimmed, displayName: trimmed }
  }
  if (trimmed.startsWith('#') || trimmed.startsWith('mailto:')) {
    return { isWeb: false, isLocalFile: false, resolvedPath: trimmed, displayName: trimmed }
  }

  let fullPath = trimmed
  if (fullPath.startsWith('file://')) {
    try {
      fullPath = decodeURIComponent(fullPath.replace(/^file:\/\//, ''))
    } catch {
      fullPath = fullPath.replace(/^file:\/\//, '')
    }
  }

  // Se for caminho relativo e tivermos cwd da conversa, junta para caminho absoluto
  if (!fullPath.startsWith('/') && cwd) {
    const cleanRel = fullPath.replace(/^\.\//, '')
    fullPath = cwd.endsWith('/') ? `${cwd}${cleanRel}` : `${cwd}/${cleanRel}`
  }

  const displayName = fullPath.split('/').pop() || fullPath
  return {
    isWeb: false,
    isLocalFile: true,
    resolvedPath: fullPath,
    displayName
  }
}

function normalizeMarkdown(raw: string): string {
  if (!raw) return ''
  let text = raw

  // 1. Corrige tabelas Markdown onde as linhas foram concatenadas com '||' ou '|| |'
  // Ex: "| col1 | col2 || |:--- |:--- || val1 | val2 |" -> quebra em linhas reais
  if (text.includes('||')) {
    text = text.replace(/(\|[^\n\r]*?)\s*\|\|\s*\|?/g, '$1\n|')
  }

  // 2. Garante linha em branco antes do início de tabelas Markdown
  // (CommonMark/GFM exige linha em branco prévia para não agrupar no parágrafo anterior)
  text = text.replace(/([^\n])\n(\|[^\n]+\|\n\|[\s-:]+\|)/g, '$1\n\n$2')

  return text
}

const menuItemStyle: React.CSSProperties = {
  display: 'flex',
  alignItems: 'center',
  gap: 8,
  padding: '6px 10px',
  borderRadius: 6,
  fontSize: 13,
  color: 'var(--text-primary)',
  textAlign: 'left',
  width: '100%',
  border: 'none',
  backgroundColor: 'transparent',
  cursor: 'pointer',
  transition: 'background 0.15s'
}

const REMARK_PLUGINS = [remarkGfm]
const URL_TRANSFORM = (url: string) => url

export const MarkdownRenderer: React.FC<MarkdownRendererProps> = React.memo(({ content, cwd }) => {
  const [linkMenu, setLinkMenu] = useState<{
    x: number
    y: number
    target: LinkTarget
  } | null>(null)
  const [apps, setApps] = useState<OpenWithApp[]>([])
  const [showApps, setShowApps] = useState(false)

  const menuRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!linkMenu) return
    setShowApps(false)
    if (linkMenu.target.isLocalFile && apps.length === 0) {
      void fetchOpenWithApps().then(setApps)
    }
  }, [linkMenu])

  // Fecha o menu ao clicar fora ou pressionar Escape.
  useEffect(() => {
    if (!linkMenu) return
    const handleClick = (e: MouseEvent) => {
      if (menuRef.current && menuRef.current.contains(e.target as Node)) {
        return
      }
      setLinkMenu(null)
    }
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setLinkMenu(null)
    }
    document.addEventListener('mousedown', handleClick)
    document.addEventListener('keydown', handleKeyDown)
    return () => {
      document.removeEventListener('mousedown', handleClick)
      document.removeEventListener('keydown', handleKeyDown)
    }
  }, [linkMenu])

  const normalizedContent = useMemo(() => normalizeMarkdown(content), [content])

  const components = useMemo<Components>(() => ({
    code(props) {
      const { className, children, ...rest } = props
      const match = /language-(\w+)/.exec(className || '')
      const isBlock = Boolean(match) || (typeof children === 'string' && children.includes('\n'))

      if (isBlock) {
        return (
          <CodeBlock
            language={match ? match[1] : ''}
            value={String(children).replace(/\n$/, '')}
          />
        )
      }

      return (
        <code
          {...rest}
          style={{
            fontFamily: 'var(--font-mono)',
            fontSize: '0.88em',
            padding: '2px 5px',
            borderRadius: 4,
            backgroundColor: 'var(--bg-code)',
            border: '1px solid var(--border-subtle)',
            color: 'var(--text-primary)'
          }}
        >
          {children}
        </code>
      )
    },
    table({ children }) {
      return (
        <div
          style={{
            overflowX: 'auto',
            margin: '16px 0',
            maxWidth: '100%',
            borderRadius: 8,
            border: '1px solid var(--border-subtle)',
            boxShadow: '0 2px 6px rgba(0, 0, 0, 0.15)'
          }}
        >
          <table
            style={{
              width: '100%',
              borderCollapse: 'collapse',
              fontSize: '0.9em',
              lineHeight: 1.5,
              backgroundColor: 'var(--bg-code)'
            }}
          >
            {children}
          </table>
        </div>
      )
    },
    thead({ children }) {
      return (
        <thead
          style={{
            backgroundColor: 'var(--bg-hover)',
            borderBottom: '2px solid var(--border-subtle)'
          }}
        >
          {children}
        </thead>
      )
    },
    tbody({ children }) {
      return <tbody>{children}</tbody>
    },
    tr({ children }) {
      return (
        <tr
          style={{
            borderBottom: '1px solid var(--border-subtle)',
            transition: 'background-color 0.15s ease'
          }}
        >
          {children}
        </tr>
      )
    },
    th({ children, style }) {
      return (
        <th
          style={{
            padding: '10px 14px',
            fontWeight: 600,
            color: 'var(--text-primary)',
            letterSpacing: '0.01em',
            ...style
          }}
        >
          {children}
        </th>
      )
    },
    td({ children, style }) {
      return (
        <td
          style={{
            padding: '9px 14px',
            color: 'var(--text-primary)',
            ...style
          }}
        >
          {children}
        </td>
      )
    },
    p({ children }) {
      return <p style={{ marginBottom: 12 }}>{children}</p>
    },
    hr() {
      return (
        <hr
          style={{
            border: 'none',
            borderTop: '1px solid var(--border-subtle)',
            margin: '20px 0'
          }}
        />
      )
    },
    ul({ children }) {
      return <ul style={{ paddingLeft: 24, marginBottom: 12 }}>{children}</ul>
    },
    ol({ children }) {
      return <ol style={{ paddingLeft: 24, marginBottom: 12 }}>{children}</ol>
    },
    li({ children }) {
      return <li style={{ marginBottom: 4 }}>{children}</li>
    },
    h1({ children }) {
      return <h1 style={{ fontSize: '1.4em', fontWeight: 600, margin: '16px 0 8px 0' }}>{children}</h1>
    },
    h2({ children }) {
      return <h2 style={{ fontSize: '1.25em', fontWeight: 600, margin: '14px 0 6px 0' }}>{children}</h2>
    },
    h3({ children }) {
      return <h3 style={{ fontSize: '1.1em', fontWeight: 600, margin: '12px 0 4px 0' }}>{children}</h3>
    },
    blockquote({ children }) {
      return (
        <blockquote
          style={{
            borderLeft: '3px solid var(--accent-blue)',
            paddingLeft: 12,
            margin: '12px 0',
            color: 'var(--text-muted)'
          }}
        >
          {children}
        </blockquote>
      )
    },
    a({ href, children }) {
      const target = resolveLink(href, cwd)

      return (
        <a
          href={href}
          onClick={(e) => {
            e.preventDefault()
            if (target.isWeb) {
              void openExternalURL(target.resolvedPath)
            } else if (target.isLocalFile) {
              void openExternalURL(target.resolvedPath)
            }
          }}
          onContextMenu={(e) => {
            e.preventDefault()
            e.stopPropagation()
            setLinkMenu({
              x: e.clientX,
              y: e.clientY,
              target
            })
          }}
          title={
            target.isLocalFile
              ? `${target.resolvedPath} (Clique para abrir, botão direito para opções)`
              : href
          }
          style={{
            color: 'var(--accent-blue)',
            textDecoration: 'underline',
            cursor: 'pointer',
            wordBreak: 'break-all'
          }}
        >
          {children}
        </a>
      )
    }
  }), [cwd])

  return (
    <div style={{ lineHeight: 1.6, fontSize: 15, color: 'var(--text-primary)', wordBreak: 'break-word', position: 'relative' }}>
      <Markdown
        remarkPlugins={REMARK_PLUGINS}
        urlTransform={URL_TRANSFORM}
        components={components}
      >
        {normalizedContent}
      </Markdown>

      {/* Menu de Contexto para Links e Arquivos.
          Renderizado em portal porque `.chat-msg-item` usa `content-visibility`, que
          cria um containing block e quebraria o posicionamento `fixed`. */}
      {linkMenu && createPortal(
        <div
          ref={menuRef}
          style={{
            position: 'fixed',
            top: Math.min(linkMenu.y, window.innerHeight - 150),
            left: Math.min(linkMenu.x, window.innerWidth - 240),
            zIndex: 10000,
            minWidth: 210,
            backgroundColor: 'var(--bg-dropdown)',
            border: '1px solid var(--border-card)',
            borderRadius: 8,
            boxShadow: 'var(--shadow-dropdown)',
            padding: 4,
            display: 'flex',
            flexDirection: 'column',
            gap: 2
          }}
          onMouseDown={(e) => e.stopPropagation()}
          onClick={(e) => e.stopPropagation()}
        >
          {linkMenu.target.isLocalFile ? (
            <>
              <button
                type="button"
                onClick={() => {
                  const p = linkMenu.target.resolvedPath
                  setLinkMenu(null)
                  void openExternalURL(p)
                }}
                style={menuItemStyle}
                onMouseEnter={(e) => { e.currentTarget.style.backgroundColor = 'var(--bg-sidebar-hover)' }}
                onMouseLeave={(e) => { e.currentTarget.style.backgroundColor = 'transparent' }}
              >
                <FileIcon size={14} />
                <span>Abrir arquivo</span>
              </button>

              <button
                type="button"
                onClick={() => {
                  const p = linkMenu.target.resolvedPath
                  setLinkMenu(null)
                  void openArtifactFolder(p)
                }}
                style={menuItemStyle}
                onMouseEnter={(e) => { e.currentTarget.style.backgroundColor = 'var(--bg-sidebar-hover)' }}
                onMouseLeave={(e) => { e.currentTarget.style.backgroundColor = 'transparent' }}
              >
                <FolderIcon size={14} />
                <span>Abrir pasta no sistema</span>
              </button>

              {apps.length > 0 && (
                <>
                  <button
                    type="button"
                    onClick={() => setShowApps((v) => !v)}
                    style={menuItemStyle}
                    onMouseEnter={(e) => { e.currentTarget.style.backgroundColor = 'var(--bg-sidebar-hover)' }}
                    onMouseLeave={(e) => { e.currentTarget.style.backgroundColor = 'transparent' }}
                  >
                    <ExternalLinkIcon size={14} />
                    <span style={{ flex: 1 }}>Abrir com…</span>
                    <span style={{ fontSize: 10, color: 'var(--text-muted)' }}>{showApps ? '▾' : '▸'}</span>
                  </button>
                  {showApps &&
                    apps.map((a) => (
                      <button
                        key={a.id}
                        type="button"
                        onClick={() => {
                          const p = linkMenu.target.resolvedPath
                          setLinkMenu(null)
                          void openPathWith(p, a.id)
                        }}
                        style={{ ...menuItemStyle, paddingLeft: 26, fontSize: 12.5 }}
                        onMouseEnter={(e) => { e.currentTarget.style.backgroundColor = 'var(--bg-sidebar-hover)' }}
                        onMouseLeave={(e) => { e.currentTarget.style.backgroundColor = 'transparent' }}
                      >
                        <span>{a.label}</span>
                      </button>
                    ))}
                </>
              )}

              <button
                type="button"
                onClick={() => {
                  const p = linkMenu.target.resolvedPath
                  setLinkMenu(null)
                  void copyToClipboard(p)
                }}
                style={menuItemStyle}
                onMouseEnter={(e) => { e.currentTarget.style.backgroundColor = 'var(--bg-sidebar-hover)' }}
                onMouseLeave={(e) => { e.currentTarget.style.backgroundColor = 'transparent' }}
              >
                <CopyIcon size={14} />
                <span>Copiar caminho completo</span>
              </button>
            </>
          ) : (
            <>
              <button
                type="button"
                onClick={() => {
                  const u = linkMenu.target.resolvedPath
                  setLinkMenu(null)
                  void openExternalURL(u)
                }}
                style={menuItemStyle}
                onMouseEnter={(e) => { e.currentTarget.style.backgroundColor = 'var(--bg-sidebar-hover)' }}
                onMouseLeave={(e) => { e.currentTarget.style.backgroundColor = 'transparent' }}
              >
                <ExternalLinkIcon size={14} />
                <span>Abrir no navegador</span>
              </button>

              <button
                type="button"
                onClick={() => {
                  const u = linkMenu.target.resolvedPath
                  setLinkMenu(null)
                  void copyToClipboard(u)
                }}
                style={menuItemStyle}
                onMouseEnter={(e) => { e.currentTarget.style.backgroundColor = 'var(--bg-sidebar-hover)' }}
                onMouseLeave={(e) => { e.currentTarget.style.backgroundColor = 'transparent' }}
              >
                <CopyIcon size={14} />
                <span>Copiar link</span>
              </button>
            </>
          )}
        </div>,
        document.body
      )}
    </div>
  )
})
