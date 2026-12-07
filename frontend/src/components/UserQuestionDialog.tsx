import React, { useEffect, useState } from 'react'
import { UserQuestionAnswer, UserQuestionRequest } from '../types'
import { MarkdownRenderer } from './MarkdownRenderer'
import { CheckIcon } from './icons'

interface UserQuestionDialogProps {
  request: UserQuestionRequest | null
  cwd?: string
  onSubmit: (callId: string, answers: UserQuestionAnswer[], skipped: boolean) => Promise<void> | void
}

export const UserQuestionDialog: React.FC<UserQuestionDialogProps> = ({
  request,
  cwd,
  onSubmit
}) => {
  const [selectedMap, setSelectedMap] = useState<Record<string, string[]>>({})
  const [customMap, setCustomMap] = useState<Record<string, string>>({})
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    setSelectedMap({})
    setCustomMap({})
    setSubmitting(false)
  }, [request?.callId])

  if (!request) return null

  const isPlanReview = request.kind === 'plan_review'
  const firstQuestion = request.questions[0]

  const toggleOption = (qId: string, label: string, multi: boolean) => {
    setSelectedMap((prev) => {
      const current = prev[qId] || []
      if (!multi) {
        return { ...prev, [qId]: [label] }
      }
      if (current.includes(label)) {
        return { ...prev, [qId]: current.filter((x) => x !== label) }
      }
      return { ...prev, [qId]: [...current, label] }
    })
  }

  const handleConfirm = async (overrideAnswers?: UserQuestionAnswer[], skipped = false) => {
    if (submitting) return
    setSubmitting(true)
    try {
      const answers: UserQuestionAnswer[] =
        overrideAnswers ||
        request.questions.map((q) => ({
          id: q.id,
          selected: selectedMap[q.id] || [],
          custom: customMap[q.id]?.trim() || undefined
        }))
      await onSubmit(request.callId, answers, skipped)
    } finally {
      setSubmitting(false)
    }
  }

  if (isPlanReview && firstQuestion) {
    const feedback = customMap[firstQuestion.id] || ''
    return (
      <div
        style={{
          position: 'fixed',
          inset: 0,
          backgroundColor: 'rgba(0, 0, 0, 0.72)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          zIndex: 9999,
          backdropFilter: 'blur(3px)'
        }}
        onClick={(e) => e.stopPropagation()}
      >
        <div
          style={{
            width: 700,
            maxWidth: '94vw',
            maxHeight: '88vh',
            backgroundColor: 'var(--bg-modal)',
            borderRadius: 16,
            border: '1px solid var(--accent-blue)',
            boxShadow: '0 18px 46px rgba(0,0,0,0.6)',
            padding: 22,
            display: 'flex',
            flexDirection: 'column',
            gap: 14,
            overflow: 'hidden'
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
            <div>
              <h2 style={{ margin: 0, fontSize: 16, fontWeight: 600, color: 'var(--text-primary)' }}>
                {request.title || 'Revisão do Plano de Execução'}
              </h2>
              <p style={{ margin: '4px 0 0 0', fontSize: 12, color: 'var(--text-muted)' }}>
                {firstQuestion.question}
              </p>
            </div>
            <span
              style={{
                fontSize: 11,
                fontWeight: 600,
                padding: '3px 9px',
                borderRadius: 8,
                backgroundColor: 'rgba(66, 133, 244, 0.15)',
                color: 'var(--accent-blue)'
              }}
            >
              MODO PLANO
            </span>
          </div>

          {firstQuestion.detail && (
            <div
              className="selectable"
              style={{
                flex: 1,
                minHeight: 160,
                maxHeight: '48vh',
                overflowY: 'auto',
                padding: '12px 16px',
                borderRadius: 10,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-card)'
              }}
            >
              <MarkdownRenderer content={firstQuestion.detail} cwd={cwd} />
            </div>
          )}

          <textarea
            value={feedback}
            onChange={(e) => setCustomMap((p) => ({ ...p, [firstQuestion.id]: e.target.value }))}
            placeholder="Feedback opcional para revisar o plano (deixe vazio para aprovar diretamente)..."
            rows={2}
            style={{
              width: '100%',
              borderRadius: 10,
              border: '1px solid var(--border-card)',
              backgroundColor: 'var(--bg-prompt)',
              color: 'var(--text-primary)',
              padding: '8px 12px',
              fontSize: 13,
              resize: 'vertical'
            }}
          />

          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, flexWrap: 'wrap' }}>
            <button
              type="button"
              disabled={submitting}
              onClick={() => void handleConfirm([], true)}
              style={{
                padding: '8px 14px',
                borderRadius: 8,
                border: '1px solid var(--border-card)',
                backgroundColor: 'transparent',
                color: 'var(--text-muted)',
                fontSize: 13,
                cursor: 'pointer'
              }}
            >
              Dispensar
            </button>
            <button
              type="button"
              disabled={submitting}
              onClick={() =>
                void handleConfirm([
                  {
                    id: firstQuestion.id,
                    selected: ['Keep planning'],
                    custom: feedback.trim() || 'Ajustar o plano.'
                  }
                ])
              }
              style={{
                padding: '8px 14px',
                borderRadius: 8,
                border: '1px solid var(--border-card)',
                backgroundColor: 'var(--bg-pill)',
                color: 'var(--text-primary)',
                fontSize: 13,
                fontWeight: 500,
                cursor: 'pointer'
              }}
            >
              Continuar planejando
            </button>
            <button
              type="button"
              disabled={submitting}
              onClick={() =>
                void handleConfirm([
                  {
                    id: firstQuestion.id,
                    selected: ['Approve']
                  }
                ])
              }
              style={{
                padding: '8px 16px',
                borderRadius: 8,
                border: 'none',
                backgroundColor: 'var(--accent-blue)',
                color: '#ffffff',
                fontSize: 13,
                fontWeight: 600,
                cursor: 'pointer',
                display: 'inline-flex',
                alignItems: 'center',
                gap: 6
              }}
            >
              <CheckIcon size={14} /> Aprovar e Executar
            </button>
          </div>
        </div>
      </div>
    )
  }

  return (
    <div
      style={{
        position: 'fixed',
        inset: 0,
        backgroundColor: 'rgba(0, 0, 0, 0.7)',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        zIndex: 9999,
        backdropFilter: 'blur(3px)'
      }}
      onClick={(e) => e.stopPropagation()}
    >
      <div
        style={{
          width: 560,
          maxWidth: '92vw',
          maxHeight: '85vh',
          backgroundColor: 'var(--bg-modal)',
          borderRadius: 16,
          border: '1px solid var(--accent-blue)',
          boxShadow: '0 16px 40px rgba(0,0,0,0.6)',
          padding: 22,
          display: 'flex',
          flexDirection: 'column',
          gap: 14,
          overflowY: 'auto'
        }}
      >
        <h2 style={{ margin: 0, fontSize: 16, fontWeight: 600, color: 'var(--text-primary)' }}>
          {request.title || 'O agente precisa da sua confirmação'}
        </h2>

        {request.questions.map((q) => {
          const chosen = selectedMap[q.id] || []
          const multi = Boolean(q.multiSelect)
          return (
            <div
              key={q.id}
              style={{
                display: 'flex',
                flexDirection: 'column',
                gap: 8,
                padding: 12,
                borderRadius: 12,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-card)'
              }}
            >
              {q.header && (
                <span style={{ fontSize: 11, fontWeight: 600, color: 'var(--accent-blue)', textTransform: 'uppercase' }}>
                  {q.header}
                </span>
              )}
              <div style={{ fontSize: 13.5, fontWeight: 500, color: 'var(--text-primary)' }}>{q.question}</div>

              {q.options && q.options.length > 0 && (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  {q.options.map((opt) => {
                    const active = chosen.includes(opt.label)
                    return (
                      <button
                        key={opt.label}
                        type="button"
                        onClick={() => toggleOption(q.id, opt.label, multi)}
                        style={{
                          textAlign: 'left',
                          padding: '8px 10px',
                          borderRadius: 8,
                          border: active ? '1px solid var(--accent-blue)' : '1px solid var(--border-card)',
                          backgroundColor: active ? 'rgba(66,133,244,0.14)' : 'var(--bg-prompt)',
                          cursor: 'pointer',
                          display: 'flex',
                          flexDirection: 'column',
                          gap: 2
                        }}
                      >
                        <span style={{ fontSize: 13, fontWeight: 500, color: 'var(--text-primary)' }}>
                          {multi ? (active ? '☑ ' : '☐ ') : active ? '● ' : '○ '}
                          {opt.label}
                        </span>
                        {opt.description && (
                          <span style={{ fontSize: 11.5, color: 'var(--text-muted)', paddingLeft: 18 }}>
                            {opt.description}
                          </span>
                        )}
                      </button>
                    )
                  })}
                </div>
              )}

              <input
                type="text"
                value={customMap[q.id] || ''}
                onChange={(e) => setCustomMap((p) => ({ ...p, [q.id]: e.target.value }))}
                placeholder="Resposta livre ou observação adicional..."
                style={{
                  borderRadius: 8,
                  border: '1px solid var(--border-card)',
                  backgroundColor: 'var(--bg-prompt)',
                  color: 'var(--text-primary)',
                  padding: '7px 10px',
                  fontSize: 12.5
                }}
              />
            </div>
          )
        })}

        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
          <button
            type="button"
            disabled={submitting}
            onClick={() => void handleConfirm([], true)}
            style={{
              padding: '8px 14px',
              borderRadius: 8,
              border: '1px solid var(--border-card)',
              backgroundColor: 'transparent',
              color: 'var(--text-muted)',
              fontSize: 13,
              cursor: 'pointer'
            }}
          >
            Pular
          </button>
          <button
            type="button"
            disabled={submitting}
            onClick={() => void handleConfirm()}
            style={{
              padding: '8px 16px',
              borderRadius: 8,
              border: 'none',
              backgroundColor: 'var(--accent-blue)',
              color: '#ffffff',
              fontSize: 13,
              fontWeight: 600,
              cursor: 'pointer'
            }}
          >
            Enviar resposta
          </button>
        </div>
      </div>
    </div>
  )
}
