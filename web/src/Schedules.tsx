import { CalendarClockIcon, CircleAlertIcon, PlayIcon, PlusIcon, SparklesIcon, Trash2Icon, XIcon } from 'lucide-react'
import { useCallback, useEffect, useState, type FormEvent } from 'react'

import { PageHeader } from '@/components/page-header'
import { SoulSelect } from '@/components/soul-select'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Spinner } from '@/components/ui/spinner'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { attempt, IconButton, notify, useConfirm } from '@/lib/app'
import { cn } from '@/lib/utils'

import { api, type CronPreview, type Endpoint, type Schedule, type ScheduleDetail, type ScheduleRun, type ScheduleTarget, type Soul, type Tool } from './api'
import { ThinkingControl } from './Chat'
import { TargetPicker } from './TargetPicker'

const MAX_TARGETS = 8
const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone
const ZONES: string[] = typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : []

const blank = (): Schedule => ({
  id: 0,
  owner_id: 0,
  name: '',
  cron: '',
  timezone: browserZone(),
  prompt: '',
  system_prompt: '',
  targets: [],
  tool_ids: [],
  enabled: true,
  next_run_at: null,
  last_run_at: null,
  last_error: '',
  running: false,
  updated_at: 0,
})

/** What is saved of a schedule: the fields the user edits, and nothing the server works out. */
const body = (s: Schedule) => ({
  name: s.name,
  cron: s.cron.trim().replace(/\s+/g, ' '),
  timezone: s.timezone.trim(),
  prompt: s.prompt,
  system_prompt: s.system_prompt,
  targets: s.targets.map((t) => ({ endpoint_id: t.endpoint_id, model: t.model, reasoning_effort: t.reasoning_effort, thinking: t.thinking })),
  tool_ids: s.tool_ids,
  enabled: s.enabled,
})

/** A time as the clock in the schedule's own zone shows it, since that is the zone the cron expression is read in. */
function when(ms: number, timeZone: string) {
  const options: Intl.DateTimeFormatOptions = { weekday: 'short', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }
  try {
    return new Intl.DateTimeFormat(undefined, { ...options, timeZone }).format(ms)
  } catch {
    return new Intl.DateTimeFormat(undefined, options).format(ms) // a zone this browser does not know
  }
}

/**
 * Schedules: a fixed prompt sent to chosen models at set times, like a crontab. Each run becomes a
 * conversation, so its answers are read (and continued) in the usual place.
 */
export function Schedules(props: {
  endpoints: Endpoint[]
  souls: Soul[]
  tools: Tool[]
  openId: number | null
  onSelect: (id: number | null) => void
  /** A run started or finished, so the conversation list has changed. */
  onRan: () => void
  onOpenSettings: () => void
}) {
  const { openId } = props
  const confirm = useConfirm()
  const [list, setList] = useState<Schedule[] | null>(null)
  const [current, setCurrent] = useState<ScheduleDetail | null>(null)
  const [creating, setCreating] = useState(false)

  const reload = useCallback(async () => {
    const schedules = await attempt(() => api<Schedule[]>('GET', '/api/schedules'))
    if (schedules) setList(schedules)
  }, [])
  useEffect(() => void reload(), [reload])

  useEffect(() => {
    setCurrent(null)
    if (openId == null) return
    let stale = false
    void attempt(() => api<ScheduleDetail>('GET', `/api/schedules/${openId}`)).then((res) => {
      if (stale) return
      if (res) {
        setCreating(false)
        setCurrent(res)
      } else props.onSelect(null)
    })
    return () => {
      stale = true
    }
  }, [openId]) // eslint-disable-line react-hooks/exhaustive-deps -- reload only when another schedule is opened

  // While a run is going, keep looking so its result and the schedule's status show up when it ends.
  const anyRunning = (list ?? []).some((s) => s.running) || !!current?.schedule.running
  const { onRan } = props
  useEffect(() => {
    if (!anyRunning) return
    const timer = window.setInterval(() => {
      void reload()
      if (openId != null) {
        void api<ScheduleDetail>('GET', `/api/schedules/${openId}`)
          .then((res) => {
            setCurrent((cur) => (cur?.schedule.id === res.schedule.id ? res : cur))
            if (!res.schedule.running) onRan()
          })
          .catch(() => undefined) // a failed poll is retried by the next one
      }
    }, 3000)
    return () => window.clearInterval(timer)
  }, [anyRunning, openId, reload, onRan])

  async function save(draft: Schedule) {
    const res = await attempt(() =>
      draft.id ? api<ScheduleDetail>('PUT', `/api/schedules/${draft.id}`, body(draft)) : api<ScheduleDetail>('POST', '/api/schedules', body(draft)),
    )
    if (!res) return
    notify('已儲存')
    setCreating(false)
    setCurrent(res)
    void reload()
    if (res.schedule.id !== openId) props.onSelect(res.schedule.id)
  }

  async function remove(s: Schedule) {
    const ok = await confirm({ title: `刪除排程「${s.name}」？`, description: '已經執行過的對話會保留。', action: '刪除', destructive: true })
    if (ok && (await attempt(() => api('DELETE', `/api/schedules/${s.id}`)))) {
      props.onSelect(null)
      void reload()
    }
  }

  async function runNow(s: Schedule) {
    if (!(await attempt(() => api<{ conversation_id: string }>('POST', `/api/schedules/${s.id}/run`)))) return
    notify('已開始執行')
    const res = await attempt(() => api<ScheduleDetail>('GET', `/api/schedules/${s.id}`))
    if (res) setCurrent(res)
    void reload()
    props.onRan()
  }

  const editing = creating ? null : current

  return (
    <div className="flex h-full min-h-0 flex-col">
      <PageHeader>
        <h1 className="font-medium">排程</h1>
        <Button
          size="sm"
          className="ml-auto"
          onClick={() => {
            props.onSelect(null)
            setCreating(true)
          }}
        >
          <PlusIcon /> 新增排程
        </Button>
      </PageHeader>
      <div className="flex min-h-0 flex-1 max-md:flex-col">
        <div className="flex w-80 shrink-0 flex-col gap-1 overflow-y-auto border-r p-3 max-md:max-h-64 max-md:w-full max-md:border-r-0 max-md:border-b">
          {list != null && list.length === 0 && <p className="px-2 py-1 text-sm text-muted-foreground">還沒有排程</p>}
          {(list ?? []).map((s) => (
            <a
              key={s.id}
              href={`#/schedules/${s.id}`}
              className={cn('flex flex-col gap-0.5 rounded-md px-2 py-1.5 text-sm hover:bg-muted', s.id === openId && !creating && 'bg-muted')}
            >
              <span className="flex items-center gap-1.5">
                <span className={cn('min-w-0 flex-1 truncate font-medium', !s.enabled && 'text-muted-foreground')}>{s.name}</span>
                {s.running && <Spinner className="size-3.5 shrink-0" aria-label="執行中" />}
                {!s.running && s.last_error && <CircleAlertIcon className="size-3.5 shrink-0 text-destructive" aria-label="上次執行有錯誤" />}
              </span>
              <span className="truncate text-xs text-muted-foreground">
                {s.enabled && s.next_run_at != null ? `下次 ${when(s.next_run_at, s.timezone)}` : '已停用'}
              </span>
            </a>
          ))}
        </div>
        <div className="min-h-0 min-w-0 flex-1 overflow-y-auto p-4">
          {creating || editing ? (
            <ScheduleEditor
              key={editing?.schedule.id ?? 0}
              schedule={editing?.schedule ?? null}
              runs={editing?.runs ?? []}
              endpoints={props.endpoints}
              souls={props.souls}
              tools={props.tools}
              onSave={(draft) => void save(draft)}
              onDelete={() => editing && void remove(editing.schedule)}
              onRun={() => editing && void runNow(editing.schedule)}
              onOpenSettings={props.onOpenSettings}
            />
          ) : (
            <Empty className="h-full">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <CalendarClockIcon />
                </EmptyMedia>
                <EmptyTitle>讓模型定時做固定的工作</EmptyTitle>
                <EmptyDescription>
                  排程會在指定的時間，把同一段提示詞送給你選的模型。每次執行都會產生一個新對話，可以像一般對話一樣檢視與追問。
                </EmptyDescription>
              </EmptyHeader>
              <EmptyContent>{list != null && list.length > 0 && <p className="text-sm text-muted-foreground">從左側選一個排程。</p>}</EmptyContent>
            </Empty>
          )}
        </div>
      </div>
    </div>
  )
}

function ScheduleEditor(props: {
  /** Null for a schedule that is being created. */
  schedule: Schedule | null
  runs: ScheduleRun[]
  endpoints: Endpoint[]
  souls: Soul[]
  tools: Tool[]
  onSave: (draft: Schedule) => void
  onDelete: () => void
  onRun: () => void
  onOpenSettings: () => void
}) {
  const { schedule, runs } = props
  const [draft, setDraft] = useState<Schedule>(() => schedule ?? blank())
  const [picking, setPicking] = useState(false)
  const [words, setWords] = useState('')
  const [translating, setTranslating] = useState(false)
  const [preview, setPreview] = useState<{ runs: number[]; error: string } | null>(null)
  const isNew = !schedule
  const dirty = isNew || JSON.stringify(body(draft)) !== JSON.stringify(body(schedule))
  const patch = (p: Partial<Schedule>) => setDraft((d) => ({ ...d, ...p }))

  // The next run times are what tell a right expression from a merely valid one, so they follow every edit.
  const { cron, timezone } = body(draft)
  useEffect(() => {
    if (!cron) {
      setPreview(null)
      return
    }
    let stale = false
    const timer = window.setTimeout(() => {
      api<CronPreview>('POST', '/api/schedules/preview', { cron, timezone })
        .then((res) => !stale && setPreview({ runs: res.next_runs, error: '' }))
        .catch((e: Error) => !stale && setPreview({ runs: [], error: e.message }))
    }, 300)
    return () => {
      stale = true
      window.clearTimeout(timer)
    }
  }, [cron, timezone])

  /** Has the schedule's first model turn a description in words into a cron expression. */
  async function translate() {
    const model = draft.targets[0]
    if (!model || !words.trim()) return
    setTranslating(true)
    const res = await attempt(() =>
      api<CronPreview>('POST', '/api/schedules/translate', { text: words, timezone, endpoint_id: model.endpoint_id, model: model.model }),
    )
    setTranslating(false)
    if (res) patch({ cron: res.cron })
  }

  function addTargets(endpointId: number, models: string[]) {
    const endpoint = props.endpoints.find((e) => e.id === endpointId)
    const added: ScheduleTarget[] = models
      .filter((m) => !draft.targets.some((t) => t.endpoint_id === endpointId && t.model === m))
      .map((model) => ({ endpoint_id: endpointId, endpoint_name: endpoint?.name ?? '', model, usable: true, reasoning_effort: '', thinking: '' }))
    if (draft.targets.length + added.length > MAX_TARGETS) notify(`一個排程最多 ${MAX_TARGETS} 個模型`)
    patch({ targets: [...draft.targets, ...added].slice(0, MAX_TARGETS) })
    setPicking(false)
  }

  function submit(e: FormEvent) {
    e.preventDefault()
    props.onSave(draft)
  }

  const canSave = dirty && draft.prompt.trim() !== '' && draft.targets.length > 0 && cron !== '' && !preview?.error

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-6">
      {schedule && (
        <div className="flex flex-col gap-2">
          <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
            {schedule.running ? (
              <Badge variant="secondary">
                <Spinner /> 執行中
              </Badge>
            ) : (
              <Badge variant={schedule.enabled ? 'secondary' : 'outline'}>{schedule.enabled ? '啟用中' : '已停用'}</Badge>
            )}
            {schedule.enabled && schedule.next_run_at != null && <span>下次執行 {when(schedule.next_run_at, schedule.timezone)}</span>}
            {schedule.last_run_at != null && <span>上次執行 {when(schedule.last_run_at, schedule.timezone)}</span>}
          </div>
          {schedule.last_error && !schedule.running && (
            <Alert variant="destructive">
              <CircleAlertIcon />
              <AlertTitle>上次執行有錯誤</AlertTitle>
              <AlertDescription>{schedule.last_error}</AlertDescription>
            </Alert>
          )}
        </div>
      )}

      <form onSubmit={submit}>
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="schedule-name">名稱</FieldLabel>
            <Input id="schedule-name" value={draft.name} onChange={(e) => patch({ name: e.target.value })} placeholder="留空會用提示詞的開頭" maxLength={100} />
          </Field>
          <Field>
            <FieldLabel htmlFor="schedule-prompt">提示詞</FieldLabel>
            <Textarea
              id="schedule-prompt"
              rows={6}
              value={draft.prompt}
              onChange={(e) => patch({ prompt: e.target.value })}
              className="max-h-96 font-mono text-sm"
              placeholder="每次執行都會把這段文字送給模型"
              required
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="schedule-soul">人設（system prompt）</FieldLabel>
            <SoulSelect id="schedule-soul" souls={props.souls} systemPrompt={draft.system_prompt} onChange={(system_prompt) => patch({ system_prompt })} />
            <Textarea
              rows={2}
              value={draft.system_prompt}
              onChange={(e) => patch({ system_prompt: e.target.value })}
              className="max-h-64 font-mono text-sm"
              placeholder="不使用 system prompt"
              aria-label="system prompt"
            />
          </Field>

          <Field>
            <FieldLabel>模型</FieldLabel>
            {draft.targets.length > 0 && (
              <ul className="flex flex-col divide-y rounded-md border">
                {draft.targets.map((t, i) => (
                  <li key={`${t.endpoint_id}/${t.model}`} className="flex items-center gap-2 py-1 pr-1 pl-3 text-sm">
                    <span className="min-w-0 flex-1 truncate">
                      <span className="font-medium">{t.model}</span>
                      <span className={cn('ml-2 text-xs', t.usable ? 'text-muted-foreground' : 'text-destructive')}>
                        {t.usable ? t.endpoint_name : '端點已無法使用，執行時會略過'}
                      </span>
                    </span>
                    <ThinkingControl
                      // Negative so its element ids cannot meet those of a conversation's columns.
                      target={{ ...t, id: -1 - i }}
                      editable
                      onSave={(options) => patch({ targets: draft.targets.map((x, j) => (j === i ? { ...x, ...options } : x)) })}
                    />
                    <IconButton label={`移除 ${t.model}`} size="icon-xs" type="button" onClick={() => patch({ targets: draft.targets.filter((_, j) => j !== i) })}>
                      <XIcon />
                    </IconButton>
                  </li>
                ))}
              </ul>
            )}
            <Button type="button" variant="outline" size="sm" className="w-fit" disabled={draft.targets.length >= MAX_TARGETS} onClick={() => setPicking(true)}>
              <PlusIcon /> 新增模型
            </Button>
            <FieldDescription>選多個模型時，每次執行會在同一個對話裡並排回答。</FieldDescription>
          </Field>

          <Field>
            <FieldLabel>工具</FieldLabel>
            {props.tools.length === 0 ? (
              <FieldDescription>
                還沒有設定任何工具。
                <button type="button" className="underline underline-offset-4" onClick={props.onOpenSettings}>
                  前往設定
                </button>
              </FieldDescription>
            ) : (
              <>
                <div className="flex flex-col gap-2">
                  {props.tools.map((t) => (
                    <label key={t.id} className="flex items-center gap-2 text-sm">
                      <Checkbox
                        checked={draft.tool_ids.includes(t.id)}
                        onCheckedChange={(on) => patch({ tool_ids: on === true ? [...draft.tool_ids, t.id] : draft.tool_ids.filter((id) => id !== t.id) })}
                      />
                      {t.name}
                    </label>
                  ))}
                </div>
                <FieldDescription>排程只能使用這裡勾選的工具；之後新增的工具不會自動加入。</FieldDescription>
              </>
            )}
          </Field>

          <Field>
            <FieldLabel htmlFor="schedule-words">執行時間</FieldLabel>
            <div className="flex gap-2">
              <Input
                id="schedule-words"
                value={words}
                onChange={(e) => setWords(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key !== 'Enter') return
                  e.preventDefault() // Enter here converts; it must not save the schedule
                  void translate()
                }}
                placeholder="用文字描述，例如：每個工作日早上九點"
                maxLength={500}
              />
              <Button type="button" variant="outline" disabled={translating || !words.trim() || draft.targets.length === 0} onClick={() => void translate()}>
                {translating ? <Spinner /> : <SparklesIcon />} 轉成 cron
              </Button>
            </div>
            <FieldDescription>
              {draft.targets.length === 0 ? '先新增模型，才能用它把文字轉成 cron。' : `由 ${draft.targets[0].model} 轉換；也可以直接在下面輸入 cron。`}
            </FieldDescription>
            <div className="flex gap-2 max-sm:flex-col">
              <Input
                value={draft.cron}
                onChange={(e) => patch({ cron: e.target.value })}
                className="font-mono"
                placeholder="分 時 日 月 星期，例如 0 9 * * 1-5"
                aria-label="cron 表達式"
                aria-invalid={!!preview?.error}
                autoComplete="off"
                spellCheck={false}
                required
              />
              <Input
                value={draft.timezone}
                onChange={(e) => patch({ timezone: e.target.value })}
                list="schedule-zones"
                className="sm:max-w-56"
                placeholder="時區，例如 Asia/Taipei"
                aria-label="時區"
                autoComplete="off"
                spellCheck={false}
                required
              />
              <datalist id="schedule-zones">
                {ZONES.map((z) => (
                  <option key={z} value={z} />
                ))}
              </datalist>
            </div>
            {preview?.error ? (
              <p className="text-sm text-destructive">{preview.error}</p>
            ) : preview ? (
              <div className="rounded-md bg-muted px-3 py-2 text-sm">
                <div className="text-xs text-muted-foreground">接下來的執行時間（{timezone}），儲存前請確認</div>
                <ul className="mt-1 font-mono text-xs">
                  {preview.runs.map((ms) => (
                    <li key={ms}>{when(ms, timezone)}</li>
                  ))}
                </ul>
              </div>
            ) : (
              <FieldDescription>最短每 5 分鐘執行一次。伺服器停機時錯過的執行不會補跑；上一次還沒結束時，這一次會跳過。</FieldDescription>
            )}
          </Field>

          <Field orientation="horizontal">
            <Switch id="schedule-enabled" checked={draft.enabled} onCheckedChange={(enabled) => patch({ enabled })} />
            <FieldContent>
              <FieldLabel htmlFor="schedule-enabled">啟用</FieldLabel>
              <FieldDescription>停用後不會自動執行，但仍可以手動執行。</FieldDescription>
            </FieldContent>
          </Field>
          <Field orientation="horizontal" className="justify-end">
            {!isNew && (
              <Button type="button" variant="outline" className="mr-auto" onClick={props.onDelete}>
                <Trash2Icon /> 刪除
              </Button>
            )}
            {!isNew && (
              <Button type="button" variant="outline" disabled={dirty || schedule.running} title={dirty ? '請先儲存變更' : undefined} onClick={props.onRun}>
                <PlayIcon /> 立即執行
              </Button>
            )}
            <Button type="submit" disabled={!canSave}>
              {isNew ? '新增' : '儲存變更'}
            </Button>
          </Field>
        </FieldGroup>
      </form>

      {!isNew && (
        <section className="flex flex-col gap-2">
          <h2 className="font-medium">執行紀錄</h2>
          {runs.length === 0 ? (
            <p className="text-sm text-muted-foreground">還沒有執行過。</p>
          ) : (
            <ul className="flex flex-col divide-y rounded-md border">
              {runs.map((run) => (
                <li key={run.id}>
                  <a href={`#/c/${run.id}`} className="flex items-center gap-2 px-3 py-2 text-sm hover:bg-muted">
                    <span className="min-w-0 flex-1 truncate">{run.title}</span>
                    {run.running ? (
                      <Badge variant="secondary">
                        <Spinner /> 執行中
                      </Badge>
                    ) : run.errors > 0 ? (
                      <Badge variant="destructive">{run.errors === run.answers ? '失敗' : `${run.errors} 個模型失敗`}</Badge>
                    ) : (
                      <Badge variant="outline">{run.answers} 個回應</Badge>
                    )}
                  </a>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}

      {picking && <TargetPicker endpoints={props.endpoints} onPick={addTargets} onClose={() => setPicking(false)} onOpenSettings={props.onOpenSettings} />}
    </div>
  )
}
