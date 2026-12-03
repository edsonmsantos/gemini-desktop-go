import React, { useState, useEffect, useCallback } from 'react'
import { ExecutionMode, ScheduledRun, ScheduledTask } from '../types'
import {
  createSchedule,
  deleteSchedule,
  fetchScheduleRuns,
  fetchSchedules,
  runScheduleNow,
  toggleSchedule,
  updateSchedule,
  wsManager
} from '../api'
import { FolderIcon, PenIcon, RefreshIcon, SpinnerIcon, TrashIcon } from './icons'

interface SchedulesTabProps {
  defaultCwd?: string
  onOpenConversation?: (conversationId: string) => void
}

type SchedulePreset = 'interval' | 'daily' | 'weekly' | 'once' | 'cron'

function parsePresetFromExpr(expr: string): {
  preset: SchedulePreset
  intervalVal: string
  timeStr: string
  weekday: string
  onceLocal: string
  rawCron: string
} {
  const trimmed = (expr || '').trim()
  if (trimmed.startsWith('@every ')) {
    return {
      preset: 'interval',
      intervalVal: trimmed.slice('@every '.length).trim() || '30m',
      timeStr: '08:00',
      weekday: '1',
      onceLocal: '',
      rawCron: trimmed
    }
  }
  if (trimmed.startsWith('once:')) {
    const ms = Number(trimmed.slice('once:'.length))
    let local = ''
    if (!Number.isNaN(ms) && ms > 0) {
      const d = new Date(ms)
      const pad = (n: number) => String(n).padStart(2, '0')
      local = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
    }
    return {
      preset: 'once',
      intervalVal: '30m',
      timeStr: '08:00',
      weekday: '1',
      onceLocal: local,
      rawCron: trimmed
    }
  }
  const parts = trimmed.split(/\s+/)
  if (parts.length === 5 && /^\d+$/.test(parts[0]) && /^\d+$/.test(parts[1])) {
    const mm = parts[0].padStart(2, '0')
    const hh = parts[1].padStart(2, '0')
    if (parts[2] === '*' && parts[3] === '*' && parts[4] === '*') {
      return { preset: 'daily', intervalVal: '30m', timeStr: `${hh}:${mm}`, weekday: '1', onceLocal: '', rawCron: trimmed }
    }
    if (parts[2] === '*' && parts[3] === '*' && /^[0-7]$/.test(parts[4])) {
      return {
        preset: 'weekly',
        intervalVal: '30m',
        timeStr: `${hh}:${mm}`,
        weekday: parts[4] === '7' ? '0' : parts[4],
        onceLocal: '',
        rawCron: trimmed
      }
    }
  }
  return { preset: 'cron', intervalVal: '30m', timeStr: '08:00', weekday: '1', onceLocal: '', rawCron: trimmed || '0 8 * * *' }
}

function formatDateTime(ms: number): string {
  if (!ms || ms <= 0) return '—'
  return new Date(ms).toLocaleString('pt-BR', {
    day: '2-digit',
    month: '2-digit',
    hour: '2-digit',
    minute: '2-digit'
  })
}

function describeSchedule(expr: string): string {
  const parsed = parsePresetFromExpr(expr)
  switch (parsed.preset) {
    case 'interval':
      return `A cada ${parsed.intervalVal}`
    case 'daily':
      return `Diariamente às ${parsed.timeStr}`
    case 'weekly': {
      const days = ['Domingo', 'Segunda', 'Terça', 'Quarta', 'Quinta', 'Sexta', 'Sábado']
      return `${days[Number(parsed.weekday)] || 'Semanal'} às ${parsed.timeStr}`
    }
    case 'once':
      return parsed.onceLocal ? `Uma vez em ${parsed.onceLocal.replace('T', ' ')}` : expr
    default:
      return expr
  }
}

export const SchedulesTab: React.FC<SchedulesTabProps> = ({ defaultCwd = '', onOpenConversation }) => {
  const [tasks, setTasks] = useState<ScheduledTask[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [feedback, setFeedback] = useState<string | null>(null)

  // Formulário criar/editar
  const [showForm, setShowForm] = useState(false)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [name, setName] = useState('')
  const [prompt, setPrompt] = useState('')
  const [cwd, setCwd] = useState(defaultCwd)
  const [executionMode, setExecutionMode] = useState<ExecutionMode>('ask')
  const [preset, setPreset] = useState<SchedulePreset>('daily')
  const [intervalVal, setIntervalVal] = useState('30m')
  const [timeStr, setTimeStr] = useState('08:00')
  const [weekday, setWeekday] = useState('1')
  const [onceLocal, setOnceLocal] = useState('')
  const [rawCron, setRawCron] = useState('0 8 * * *')
  const [reuseConversation, setReuseConversation] = useState(false)
  const [notifyTelegram, setNotifyTelegram] = useState(false)
  const [saving, setSaving] = useState(false)

  // Histórico de execuções
  const [historyTaskId, setHistoryTaskId] = useState<string | null>(null)
  const [runs, setRuns] = useState<ScheduledRun[]>([])
  const [loadingRuns, setLoadingRuns] = useState(false)

  const loadTasks = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      const list = await fetchSchedules()
      setTasks(list || [])
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao carregar tarefas')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadTasks()
    const unsub = wsManager.subscribe((ev) => {
      if (ev.type === 'schedule_run_updated') {
        void loadTasks()
        if (historyTaskId && ev.taskId === historyTaskId) {
          void fetchScheduleRuns(historyTaskId).then(setRuns).catch(() => {})
        }
      }
    })
    return () => unsub()
  }, [loadTasks, historyTaskId])

  const resetForm = () => {
    setEditingId(null)
    setName('')
    setPrompt('')
    setCwd(defaultCwd)
    setExecutionMode('ask')
    setPreset('daily')
    setIntervalVal('30m')
    setTimeStr('08:00')
    setWeekday('1')
    setOnceLocal('')
    setRawCron('0 8 * * *')
    setReuseConversation(false)
    setNotifyTelegram(false)
  }

  const openCreateForm = () => {
    resetForm()
    setShowForm(true)
    setError(null)
  }

  const openEditForm = (t: ScheduledTask) => {
    const parsed = parsePresetFromExpr(t.scheduleExpr)
    setEditingId(t.id)
    setName(t.name)
    setPrompt(t.prompt)
    setCwd(t.cwd || defaultCwd)
    setExecutionMode(t.executionMode || 'ask')
    setPreset(parsed.preset)
    setIntervalVal(parsed.intervalVal)
    setTimeStr(parsed.timeStr)
    setWeekday(parsed.weekday)
    setOnceLocal(parsed.onceLocal)
    setRawCron(parsed.rawCron)
    setReuseConversation(t.reuseConversation)
    setNotifyTelegram(t.notifyTelegram)
    setShowForm(true)
    setError(null)
  }

  const buildScheduleExpr = (): string => {
    switch (preset) {
      case 'interval':
        return `@every ${intervalVal}`
      case 'daily': {
        const [hh = '8', mm = '0'] = timeStr.split(':')
        return `${Number(mm)} ${Number(hh)} * * *`
      }
      case 'weekly': {
        const [hh = '8', mm = '0'] = timeStr.split(':')
        return `${Number(mm)} ${Number(hh)} * * ${weekday}`
      }
      case 'once': {
        const ms = onceLocal ? new Date(onceLocal).getTime() : 0
        return `once:${ms}`
      }
      case 'cron':
        return rawCron.trim()
    }
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)
    const scheduleExpr = buildScheduleExpr()
    setSaving(true)
    try {
      const payload = {
        name: name.trim(),
        prompt: prompt.trim(),
        cwd: cwd.trim(),
        executionMode,
        scheduleExpr,
        reuseConversation,
        notifyTelegram
      }
      if (editingId) {
        await updateSchedule(editingId, payload)
        setFeedback('Tarefa atualizada!')
      } else {
        await createSchedule(payload)
        setFeedback('Tarefa agendada criada!')
      }
      setTimeout(() => setFeedback(null), 3000)
      setShowForm(false)
      resetForm()
      await loadTasks()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao salvar tarefa')
    } finally {
      setSaving(false)
    }
  }

  const handlePickFolder = async () => {
    const dir = await window.go?.main?.App?.SelectDirectory?.()
    if (dir) setCwd(dir)
  }

  const handleRunNow = async (task: ScheduledTask) => {
    setError(null)
    try {
      await runScheduleNow(task.id)
      setFeedback(`Executando "${task.name}" em segundo plano...`)
      setTimeout(() => setFeedback(null), 3500)
      await loadTasks()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao disparar tarefa')
    }
  }

  const handleToggle = async (task: ScheduledTask) => {
    setError(null)
    try {
      await toggleSchedule(task.id, !task.enabled)
      await loadTasks()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao alterar estado')
    }
  }

  const handleDelete = async (task: ScheduledTask) => {
    if (!window.confirm(`Excluir a tarefa "${task.name}"?`)) return
    try {
      await deleteSchedule(task.id)
      if (historyTaskId === task.id) setHistoryTaskId(null)
      await loadTasks()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Falha ao excluir tarefa')
    }
  }

  const handleOpenHistory = async (taskId: string) => {
    if (historyTaskId === taskId) {
      setHistoryTaskId(null)
      return
    }
    setHistoryTaskId(taskId)
    setLoadingRuns(true)
    try {
      const list = await fetchScheduleRuns(taskId)
      setRuns(list || [])
    } catch {
      setRuns([])
    } finally {
      setLoadingRuns(false)
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12, overflowY: 'auto', flex: 1 }}>
      {/* Cabeçalho */}
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
        <div>
          <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
            Tarefas Agendadas (Cowork em segundo plano)
          </div>
          <div style={{ fontSize: 12, color: 'var(--text-muted)' }}>
            Executa prompts automaticamente no horário marcado enquanto o app estiver aberto ou na bandeja.
          </div>
        </div>
        <div style={{ display: 'flex', gap: 6, flexShrink: 0 }}>
          <button
            type="button"
            onClick={() => void loadTasks()}
            title="Atualizar lista"
            style={{
              padding: '6px 10px',
              borderRadius: 8,
              border: '1px solid var(--border-subtle)',
              backgroundColor: 'var(--bg-pill)',
              color: 'var(--text-secondary)',
              cursor: 'pointer'
            }}
          >
            <RefreshIcon size={14} />
          </button>
          <button
            type="button"
            onClick={() => (showForm ? setShowForm(false) : openCreateForm())}
            style={{
              padding: '6px 12px',
              borderRadius: 8,
              border: 'none',
              backgroundColor: 'var(--accent-blue)',
              color: '#fff',
              fontSize: 12,
              fontWeight: 600,
              cursor: 'pointer'
            }}
          >
            {showForm ? 'Cancelar' : '+ Nova tarefa'}
          </button>
        </div>
      </div>

      {error && (
        <div style={{ padding: '8px 12px', borderRadius: 8, backgroundColor: 'rgba(234,67,53,0.12)', color: 'var(--status-failed)', fontSize: 12 }}>
          {error}
        </div>
      )}
      {feedback && (
        <div style={{ padding: '8px 12px', borderRadius: 8, backgroundColor: 'rgba(52,168,83,0.12)', color: 'var(--status-completed)', fontSize: 12 }}>
          {feedback}
        </div>
      )}

      {/* Formulário */}
      {showForm && (
        <form
          onSubmit={handleSave}
          style={{
            padding: 14,
            borderRadius: 12,
            backgroundColor: 'var(--bg-sidebar)',
            border: '1px solid var(--border-subtle)',
            display: 'flex',
            flexDirection: 'column',
            gap: 10
          }}
        >
          <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
            {editingId ? 'Editar tarefa agendada' : 'Nova tarefa agendada'}
          </div>

          <input
            type="text"
            required
            placeholder="Nome da tarefa (ex.: Resumo diário de pendências)"
            value={name}
            onChange={(e) => setName(e.target.value)}
            style={{
              padding: '8px 10px',
              borderRadius: 8,
              border: '1px solid var(--border-subtle)',
              backgroundColor: 'var(--bg-app)',
              color: 'var(--text-primary)',
              fontSize: 13
            }}
          />

          <textarea
            required
            rows={3}
            placeholder="Prompt que o agente deve executar..."
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            style={{
              padding: '8px 10px',
              borderRadius: 8,
              border: '1px solid var(--border-subtle)',
              backgroundColor: 'var(--bg-app)',
              color: 'var(--text-primary)',
              fontSize: 13,
              resize: 'vertical'
            }}
          />

          <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
            <input
              type="text"
              placeholder="Pasta de trabalho (opcional — usa o workspace padrão)"
              value={cwd}
              onChange={(e) => setCwd(e.target.value)}
              style={{
                flex: 1,
                padding: '7px 10px',
                borderRadius: 8,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-app)',
                color: 'var(--text-primary)',
                fontSize: 12,
                fontFamily: 'var(--font-mono)'
              }}
            />
            <button
              type="button"
              onClick={handlePickFolder}
              style={{
                padding: '7px 10px',
                borderRadius: 8,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-pill)',
                color: 'var(--text-primary)',
                fontSize: 12,
                cursor: 'pointer',
                display: 'flex',
                alignItems: 'center',
                gap: 5
              }}
            >
              <FolderIcon size={13} />
              <span>Pasta</span>
            </button>
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
            <div>
              <label style={{ fontSize: 11, color: 'var(--text-muted)', display: 'block', marginBottom: 4 }}>
                Frequência
              </label>
              <select
                value={preset}
                onChange={(e) => setPreset(e.target.value as SchedulePreset)}
                style={{
                  width: '100%',
                  padding: '7px 10px',
                  borderRadius: 8,
                  border: '1px solid var(--border-subtle)',
                  backgroundColor: 'var(--bg-app)',
                  color: 'var(--text-primary)',
                  fontSize: 12
                }}
              >
                <option value="interval">Intervalo (a cada X)</option>
                <option value="daily">Diário (horário fixo)</option>
                <option value="weekly">Semanal (dia + horário)</option>
                <option value="once">Execução única (data/hora)</option>
                <option value="cron">Cron avançado (5 campos)</option>
              </select>
            </div>

            <div>
              <label style={{ fontSize: 11, color: 'var(--text-muted)', display: 'block', marginBottom: 4 }}>
                Permissões durante a execução
              </label>
              <select
                value={executionMode}
                onChange={(e) => setExecutionMode(e.target.value as ExecutionMode)}
                style={{
                  width: '100%',
                  padding: '7px 10px',
                  borderRadius: 8,
                  border: '1px solid var(--border-subtle)',
                  backgroundColor: 'var(--bg-app)',
                  color: 'var(--text-primary)',
                  fontSize: 12
                }}
              >
                <option value="ask">ask (pergunta antes de ações sensíveis)</option>
                <option value="full">full (acesso completo do agente)</option>
                <option value="total">total (auto-aprova tudo sem bloquear)</option>
              </select>
            </div>
          </div>

          {preset === 'interval' && (
            <select
              value={intervalVal}
              onChange={(e) => setIntervalVal(e.target.value)}
              style={{
                padding: '7px 10px',
                borderRadius: 8,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-app)',
                color: 'var(--text-primary)',
                fontSize: 12
              }}
            >
              <option value="5m">A cada 5 minutos</option>
              <option value="15m">A cada 15 minutos</option>
              <option value="30m">A cada 30 minutos</option>
              <option value="1h">A cada 1 hora</option>
              <option value="6h">A cada 6 horas</option>
              <option value="12h">A cada 12 horas</option>
            </select>
          )}

          {(preset === 'daily' || preset === 'weekly') && (
            <div style={{ display: 'flex', gap: 8 }}>
              {preset === 'weekly' && (
                <select
                  value={weekday}
                  onChange={(e) => setWeekday(e.target.value)}
                  style={{
                    flex: 1,
                    padding: '7px 10px',
                    borderRadius: 8,
                    border: '1px solid var(--border-subtle)',
                    backgroundColor: 'var(--bg-app)',
                    color: 'var(--text-primary)',
                    fontSize: 12
                  }}
                >
                  <option value="1">Segunda-feira</option>
                  <option value="2">Terça-feira</option>
                  <option value="3">Quarta-feira</option>
                  <option value="4">Quinta-feira</option>
                  <option value="5">Sexta-feira</option>
                  <option value="6">Sábado</option>
                  <option value="0">Domingo</option>
                </select>
              )}
              <input
                type="time"
                value={timeStr}
                onChange={(e) => setTimeStr(e.target.value)}
                style={{
                  padding: '7px 10px',
                  borderRadius: 8,
                  border: '1px solid var(--border-subtle)',
                  backgroundColor: 'var(--bg-app)',
                  color: 'var(--text-primary)',
                  fontSize: 12
                }}
              />
            </div>
          )}

          {preset === 'once' && (
            <input
              type="datetime-local"
              required
              value={onceLocal}
              onChange={(e) => setOnceLocal(e.target.value)}
              style={{
                padding: '7px 10px',
                borderRadius: 8,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-app)',
                color: 'var(--text-primary)',
                fontSize: 12
              }}
            />
          )}

          {preset === 'cron' && (
            <input
              type="text"
              placeholder="0 8 * * 1-5"
              value={rawCron}
              onChange={(e) => setRawCron(e.target.value)}
              style={{
                padding: '7px 10px',
                borderRadius: 8,
                border: '1px solid var(--border-subtle)',
                backgroundColor: 'var(--bg-app)',
                color: 'var(--text-primary)',
                fontSize: 12,
                fontFamily: 'var(--font-mono)'
              }}
            />
          )}

          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 14, fontSize: 12, color: 'var(--text-secondary)' }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 6, cursor: 'pointer' }}>
              <input type="checkbox" checked={reuseConversation} onChange={(e) => setReuseConversation(e.target.checked)} />
              <span>Reutilizar a mesma conversa</span>
            </label>
            <label style={{ display: 'flex', alignItems: 'center', gap: 6, cursor: 'pointer' }}>
              <input type="checkbox" checked={notifyTelegram} onChange={(e) => setNotifyTelegram(e.target.checked)} />
              <span>Enviar resumo no Telegram</span>
            </label>
          </div>

          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
            <button
              type="submit"
              disabled={saving}
              style={{
                padding: '7px 16px',
                borderRadius: 8,
                border: 'none',
                backgroundColor: 'var(--accent-blue)',
                color: '#fff',
                fontSize: 12,
                fontWeight: 600,
                cursor: saving ? 'not-allowed' : 'pointer'
              }}
            >
              {saving ? 'Salvando...' : editingId ? 'Salvar alterações' : 'Criar agendamento'}
            </button>
          </div>
        </form>
      )}

      {/* Lista */}
      {loading && tasks.length === 0 ? (
        <div style={{ display: 'flex', alignItems: 'center', gap: 8, color: 'var(--text-muted)', fontSize: 13 }}>
          <SpinnerIcon size={14} /> <span>Carregando tarefas...</span>
        </div>
      ) : tasks.length === 0 ? (
        <div style={{ padding: 20, borderRadius: 12, border: '1px dashed var(--border-subtle)', textAlign: 'center', color: 'var(--text-muted)', fontSize: 13 }}>
          Nenhuma tarefa agendada ainda. Clique em <strong>+ Nova tarefa</strong> para criar a primeira.
        </div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          {tasks.map((t) => {
            const statusColor =
              t.lastStatus === 'running'
                ? 'var(--accent-blue)'
                : t.lastStatus === 'success'
                ? 'var(--status-completed)'
                : t.lastStatus === 'error'
                ? 'var(--status-failed)'
                : 'var(--text-muted)'
            return (
              <div
                key={t.id}
                style={{
                  padding: 12,
                  borderRadius: 10,
                  backgroundColor: 'var(--bg-sidebar)',
                  border: '1px solid var(--border-subtle)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 8
                }}
              >
                <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 10 }}>
                  <div style={{ minWidth: 0, flex: 1 }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                      <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>{t.name}</span>
                      <span
                        style={{
                          fontSize: 11,
                          padding: '1px 7px',
                          borderRadius: 10,
                          backgroundColor: t.enabled ? 'rgba(52,168,83,0.14)' : 'var(--bg-pill)',
                          color: t.enabled ? 'var(--status-completed)' : 'var(--text-muted)'
                        }}
                      >
                        {t.enabled ? 'Ativa' : 'Pausada'}
                      </span>
                      <span style={{ fontSize: 11, color: 'var(--text-muted)', fontFamily: 'var(--font-mono)' }}>
                        {t.executionMode}
                      </span>
                      {t.notifyTelegram && (
                        <span style={{ fontSize: 11, color: 'var(--accent-blue)' }}>• Telegram</span>
                      )}
                    </div>
                    <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 3 }}>
                      {describeSchedule(t.scheduleExpr)} · Próxima: <strong>{formatDateTime(t.nextRunAt)}</strong>
                      {t.lastRunAt > 0 && (
                        <>
                          {' '}· Última: <span style={{ color: statusColor }}>{t.lastStatus || 'ok'}</span> ({formatDateTime(t.lastRunAt)})
                        </>
                      )}
                    </div>
                    <div
                      style={{
                        fontSize: 12,
                        color: 'var(--text-muted)',
                        marginTop: 4,
                        whiteSpace: 'nowrap',
                        overflow: 'hidden',
                        textOverflow: 'ellipsis'
                      }}
                    >
                      {t.prompt}
                    </div>
                  </div>

                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                    <button
                      type="button"
                      onClick={() => void handleRunNow(t)}
                      disabled={t.lastStatus === 'running'}
                      style={{
                        padding: '5px 9px',
                        borderRadius: 6,
                        border: 'none',
                        backgroundColor: 'var(--accent-blue)',
                        color: '#fff',
                        fontSize: 11,
                        fontWeight: 600,
                        cursor: t.lastStatus === 'running' ? 'not-allowed' : 'pointer'
                      }}
                    >
                      {t.lastStatus === 'running' ? 'Rodando...' : 'Executar'}
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleOpenHistory(t.id)}
                      style={{
                        padding: '5px 9px',
                        borderRadius: 6,
                        border: '1px solid var(--border-subtle)',
                        backgroundColor: 'var(--bg-pill)',
                        color: 'var(--text-primary)',
                        fontSize: 11,
                        cursor: 'pointer'
                      }}
                    >
                      Histórico
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleToggle(t)}
                      style={{
                        padding: '5px 9px',
                        borderRadius: 6,
                        border: '1px solid var(--border-subtle)',
                        backgroundColor: 'var(--bg-pill)',
                        color: 'var(--text-secondary)',
                        fontSize: 11,
                        cursor: 'pointer'
                      }}
                    >
                      {t.enabled ? 'Pausar' : 'Ativar'}
                    </button>
                    <button
                      type="button"
                      onClick={() => openEditForm(t)}
                      title="Editar"
                      style={{ padding: 5, borderRadius: 6, border: 'none', backgroundColor: 'transparent', color: 'var(--text-secondary)', cursor: 'pointer' }}
                    >
                      <PenIcon size={14} />
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleDelete(t)}
                      title="Excluir"
                      style={{ padding: 5, borderRadius: 6, border: 'none', backgroundColor: 'transparent', color: 'var(--status-failed)', cursor: 'pointer' }}
                    >
                      <TrashIcon size={14} />
                    </button>
                  </div>
                </div>

                {historyTaskId === t.id && (
                  <div style={{ borderTop: '1px solid var(--border-subtle)', paddingTop: 8, display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--text-muted)' }}>Últimas execuções</div>
                    {loadingRuns ? (
                      <div style={{ fontSize: 12, color: 'var(--text-muted)' }}>Carregando histórico...</div>
                    ) : runs.length === 0 ? (
                      <div style={{ fontSize: 12, color: 'var(--text-muted)' }}>Nenhuma execução registrada ainda.</div>
                    ) : (
                      runs.map((r) => (
                        <div
                          key={r.id}
                          style={{
                            padding: '6px 8px',
                            borderRadius: 6,
                            backgroundColor: 'var(--bg-app)',
                            fontSize: 12,
                            display: 'flex',
                            alignItems: 'center',
                            justifyContent: 'space-between',
                            gap: 8
                          }}
                        >
                          <div style={{ minWidth: 0, flex: 1 }}>
                            <span style={{ fontWeight: 600, color: r.status === 'success' ? 'var(--status-completed)' : r.status === 'error' ? 'var(--status-failed)' : 'var(--accent-blue)' }}>
                              {r.status}
                            </span>{' '}
                            <span style={{ color: 'var(--text-muted)' }}>({formatDateTime(r.startedAt)})</span>
                            {(r.summary || r.error) && (
                              <div style={{ color: 'var(--text-secondary)', marginTop: 2, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                                {r.error || r.summary}
                              </div>
                            )}
                          </div>
                          {r.conversationId && onOpenConversation && (
                            <button
                              type="button"
                              onClick={() => onOpenConversation(r.conversationId!)}
                              style={{
                                padding: '4px 8px',
                                borderRadius: 6,
                                border: '1px solid var(--border-subtle)',
                                backgroundColor: 'var(--bg-pill)',
                                color: 'var(--accent-blue)',
                                fontSize: 11,
                                cursor: 'pointer',
                                flexShrink: 0
                              }}
                            >
                              Abrir conversa
                            </button>
                          )}
                        </div>
                      ))
                    )}
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}
