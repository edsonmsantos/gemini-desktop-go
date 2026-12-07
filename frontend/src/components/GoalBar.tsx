import React, { useEffect, useRef, useState } from 'react'
import { fetchGoal, saveGoal } from '../api'
import { TargetIcon, CloseIcon, EditIcon, CheckIcon } from './icons'

interface GoalBarProps {
  conversationId: string
  uiMode: 'simple' | 'complete'
}

/**
 * Faixa de objetivo durável acima do composer (inspirada no GoalBar do ZCode/dsh).
 * O objetivo é persistido por conversa e injetado no system prompt, orientando
 * todos os turnos seguintes até ser concluído ou limpo.
 * Sem objetivo definido, exibe apenas uma entrada discreta para criá-lo.
 */
export const GoalBar: React.FC<GoalBarProps> = ({ conversationId, uiMode }) => {
  const [goal, setGoal] = useState<string>('')
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState('')
  const [saving, setSaving] = useState(false)
  const inputRef = useRef<HTMLTextAreaElement>(null)

  useEffect(() => {
    let alive = true
    setGoal('')
    if (!conversationId) return
    void fetchGoal(conversationId).then((g) => {
      if (alive) setGoal(g)
    })
    return () => {
      alive = false
    }
  }, [conversationId])

  useEffect(() => {
    if (editing && inputRef.current) {
      inputRef.current.focus()
      inputRef.current.setSelectionRange(draft.length, draft.length)
    }
  }, [editing])

  const startEdit = () => {
    setDraft(goal)
    setEditing(true)
  }

  const commit = async (value: string) => {
    const next = value.trim()
    setSaving(true)
    try {
      const ok = await saveGoal(conversationId, next)
      if (ok) setGoal(next)
    } finally {
      setSaving(false)
      setEditing(false)
    }
  }

  if (!conversationId) return null

  // Sem objetivo e sem edição: entrada discreta (só no modo completo).
  if (!goal && !editing) {
    if (uiMode !== 'complete') return null
    return (
      <button
        type="button"
        onClick={startEdit}
        title="Definir um objetivo para esta conversa"
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 6,
          padding: '4px 10px',
          marginBottom: 6,
          borderRadius: 10,
          border: '1px dashed var(--border-card)',
          backgroundColor: 'transparent',
          color: 'var(--text-muted)',
          fontSize: 11.5,
          cursor: 'pointer',
          alignSelf: 'flex-start'
        }}
      >
        <TargetIcon size={13} />
        Definir objetivo da conversa
      </button>
    )
  }

  return (
    <div
      style={{
        display: 'flex',
        alignItems: 'flex-start',
        gap: 8,
        padding: '7px 10px',
        marginBottom: 6,
        borderRadius: 10,
        border: '1px solid var(--accent-blue)',
        backgroundColor: 'rgba(66,133,244,0.08)'
      }}
    >
      <span style={{ display: 'flex', alignItems: 'center', marginTop: 1, flexShrink: 0 }}>
        <TargetIcon size={14} color="var(--accent-blue)" />
      </span>

      {editing ? (
        <>
          <textarea
            ref={inputRef}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey) {
                e.preventDefault()
                void commit(draft)
              } else if (e.key === 'Escape') {
                setEditing(false)
              }
            }}
            rows={2}
            placeholder="Objetivo desta conversa (Enter salva, Esc cancela)"
            style={{
              flex: 1,
              resize: 'vertical',
              minHeight: 34,
              fontSize: 12.5,
              lineHeight: 1.4,
              padding: '4px 6px',
              borderRadius: 6,
              border: '1px solid var(--border-card)',
              backgroundColor: 'var(--bg-app)',
              color: 'var(--text-primary)'
            }}
          />
          <button
            type="button"
            disabled={saving}
            onClick={() => void commit(draft)}
            title="Salvar objetivo"
            style={{ padding: 4, color: 'var(--status-completed)', cursor: saving ? 'wait' : 'pointer' }}
          >
            <CheckIcon size={15} />
          </button>
          <button
            type="button"
            onClick={() => setEditing(false)}
            title="Cancelar"
            style={{ padding: 4, color: 'var(--text-muted)', cursor: 'pointer' }}
          >
            <CloseIcon size={15} />
          </button>
        </>
      ) : (
        <>
          <div style={{ flex: 1, minWidth: 0 }}>
            <div style={{ fontSize: 10, fontWeight: 700, letterSpacing: '0.04em', color: 'var(--accent-blue)', textTransform: 'uppercase' }}>
              Objetivo
            </div>
            <div className="selectable" style={{ fontSize: 12.5, color: 'var(--text-primary)', lineHeight: 1.4, whiteSpace: 'pre-wrap' }}>
              {goal}
            </div>
          </div>
          <button
            type="button"
            onClick={startEdit}
            title="Editar objetivo"
            style={{ padding: 4, color: 'var(--text-muted)', cursor: 'pointer' }}
          >
            <EditIcon size={14} />
          </button>
          <button
            type="button"
            onClick={() => void commit('')}
            title="Limpar objetivo"
            style={{ padding: 4, color: 'var(--text-muted)', cursor: 'pointer' }}
          >
            <CloseIcon size={14} />
          </button>
        </>
      )}
    </div>
  )
}
