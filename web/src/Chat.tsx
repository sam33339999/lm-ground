import {
  ArrowUpIcon,
  BookmarkPlusIcon,
  BrainIcon,
  ChevronDownIcon,
  CircleAlertIcon,
  ClipboardCopyIcon,
  CopyPlusIcon,
  EllipsisIcon,
  FileSearchIcon,
  GlobeIcon,
  HistoryIcon,
  ImagePlusIcon,
  InfoIcon,
  LinkIcon,
  ListTreeIcon,
  PlusIcon,
  RefreshCwIcon,
  SettingsIcon,
  SlidersHorizontalIcon,
  SparklesIcon,
  SquareIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react'
import { toast } from 'sonner'
import { memo, useCallback, useEffect, useMemo, useRef, useState, type ClipboardEvent, type DragEvent, type KeyboardEvent } from 'react'

import { Reasoning, ReasoningContent, ReasoningTrigger } from '@/components/ai-elements/reasoning'
import { Shimmer } from '@/components/ai-elements/shimmer'
import { Source, Sources, SourcesContent, SourcesTrigger } from '@/components/ai-elements/sources'
import { ImageViewer } from '@/components/image-viewer'
import { PageHeader } from '@/components/page-header'
import { SoulSelect } from '@/components/soul-select'
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from '@/components/ui/accordion'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Attachment, AttachmentAction, AttachmentActions, AttachmentGroup, AttachmentMedia, AttachmentTrigger } from '@/components/ui/attachment'
import { Badge } from '@/components/ui/badge'
import { Bubble, BubbleContent } from '@/components/ui/bubble'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardFooter } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from '@/components/ui/empty'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupTextarea } from '@/components/ui/input-group'
import { Label } from '@/components/ui/label'
import { Message as MessageRow, MessageContent } from '@/components/ui/message'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import {
  MessageScroller,
  MessageScrollerButton,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageScrollerViewport,
} from '@/components/ui/message-scroller'
import { Spinner } from '@/components/ui/spinner'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useIsMobile } from '@/hooks/use-mobile'
import { attempt, CodeView, CopyButton, copyText, IconButton, notify, Response, useConfirm } from '@/lib/app'
import { cache } from '@/lib/cache'
import { conversationMarkdown, metrics } from '@/lib/export'
import { cn } from '@/lib/utils'

import {
  api,
  ApiError,
  streamGenerate,
  uploadImage,
  type ConvDetail,
  type Conversation,
  type Endpoint,
  type Message,
  type Params,
  type Target,
  type ThinkingOptions,
  type Soul,
  type Tool,
  type ToolCall,
  type User,
} from './api'
import { cellKey, ChatTimeline } from './ChatTimeline'
import { TargetPicker } from './TargetPicker'

interface Props {
  convId: string
  me: User
  endpoints: Endpoint[]
  souls: Soul[]
  tools: Tool[]
  onListChanged: () => void
  onOpen: (id: string) => void
  onDeleted: () => void
  onOpenSettings: () => void
  /** Set for admins when request logging is on: opens the raw request/response of an answer. */
  onOpenRequestLog?: (logId: number) => void
  /** Changes when this conversation was edited elsewhere (the sidebar menu) and should be reloaded. */
  syncToken: number
}

const LAST_TOOLS_KEY = 'lmg:lastTools'
const TIMELINE_KEY = 'lmg:timeline'

/** Client-side stand-in for an answer the server is generating. */
const liveMessage = (targetId: number, turn: number): Message => ({
  id: -Date.now() - Math.random(),
  target_id: targetId,
  turn,
  role: 'assistant',
  content: '',
  reasoning: '',
  images: [],
  meta: {},
  created_at: Date.now(),
  live: true,
})
const LAST_TARGETS_KEY = 'lmg:lastTargets'
const COLUMN_MIN_WIDTH = 340

export function Chat(props: Props) {
  const { convId, me } = props
  const confirm = useConfirm()
  // Start from the browser's cached copy, if any; sync() replaces it with the server's.
  const [cached] = useState(() => cache.getConversation(me.id, convId))
  const [conv, setConv] = useState<Conversation | null>(cached?.conversation ?? null)
  const [targets, setTargets] = useState<Target[]>(cached?.targets ?? [])
  const [messages, setMessages] = useState<Message[]>(cached?.messages ?? [])
  const [loadError, setLoadError] = useState('')
  const [showParams, setShowParams] = useState(false)
  const [picker, setPicker] = useState(false)
  const [detail, setDetail] = useState<Message | null>(null)
  const [viewImage, setViewImage] = useState<string | null>(null)
  const [draft] = useState(() => readDraft(convId))
  useEffect(() => sessionStorage.removeItem(draftKey(convId)), [convId]) // a draft is used once
  const [history, setHistory] = useState<{ targetId: number; turn: number } | null>(null)
  const isMobile = useIsMobile()
  const [timelineOpen, setTimelineOpen] = useState(() => localStorage.getItem(TIMELINE_KEY) !== '0')
  const [timelineSheet, setTimelineSheet] = useState(false)
  // The answer just jumped to from the timeline, outlined briefly so it can be found among the columns.
  const [flash, setFlash] = useState('')
  const flashTimer = useRef(0)
  const flashCell = useCallback((targetId: number, turn: number) => {
    window.clearTimeout(flashTimer.current)
    setFlash(cellKey(targetId, turn))
    flashTimer.current = window.setTimeout(() => setFlash(''), 1600)
  }, [])
  useEffect(() => () => window.clearTimeout(flashTimer.current), [])
  const toggleTimeline = () => {
    if (isMobile) return setTimelineSheet(true)
    localStorage.setItem(TIMELINE_KEY, timelineOpen ? '0' : '1')
    setTimelineOpen(!timelineOpen)
  }

  // Answers are generated by the server. A "stream" here only watches one; it can drop and be re-attached.
  const streams = useRef(new Map<string, AbortController>())
  // Cells whose generation was just requested and has not sent its first event yet.
  const starting = useRef(new Set<string>())
  const alive = useRef(true)
  const syncTimer = useRef(0)
  // Streamed text is buffered here and applied once per animation frame, so a fast
  // model does not trigger a render per token.
  const pending = useRef(new Map<string, { content: string; reasoning: string }>())
  const frame = useRef(0)

  const mine = conv?.owner_id === me.id

  useEffect(() => {
    if (!mine) return
    const remembered = targets
      .filter((t) => t.usable && t.endpoint_id != null)
      .map((t) => ({ endpoint_id: t.endpoint_id, model: t.model, reasoning_effort: t.reasoning_effort ?? '', thinking: t.thinking ?? '' }))
    if (remembered.length > 0) localStorage.setItem(LAST_TARGETS_KEY, JSON.stringify(remembered))
  }, [mine, targets])

  const flush = useCallback(() => {
    frame.current = 0
    if (pending.current.size === 0) return
    const deltas = pending.current
    pending.current = new Map()
    setMessages((list) =>
      list.map((m) => {
        if (!m.live || m.target_id == null) return m
        const d = deltas.get(cellKey(m.target_id, m.turn))
        return d ? { ...m, content: m.content + d.content, reasoning: m.reasoning + d.reasoning } : m
      }),
    )
  }, [])

  // sync and watch call each other, so they go through refs.
  const syncRef = useRef<() => Promise<void>>(async () => {})
  const scheduleSync = useCallback((ms: number) => {
    window.clearTimeout(syncTimer.current)
    if (alive.current) syncTimer.current = window.setTimeout(() => void syncRef.current(), ms)
  }, [])

  /**
   * Follows one answer as the server generates it. attach=false asks the server to start it first.
   * If the connection drops the answer keeps being generated; sync() then finds it and re-attaches.
   */
  const watch = useCallback(
    async (targetId: number, turn: number, attach: boolean) => {
      const key = cellKey(targetId, turn)
      if (streams.current.has(key)) return
      const ctrl = new AbortController()
      streams.current.set(key, ctrl)
      const isCell = (m: Message) => m.target_id === targetId && m.turn === turn
      const updateLive = (update: (m: Message) => Message) => setMessages((list) => list.map((m) => (m.live && isCell(m) ? update(m) : m)))
      if (!attach) {
        starting.current.add(key)
        // The previous answer (if any) stays in the list as history; the server marks it the same way.
        setMessages((list) => [...list.map((m) => (isCell(m) && !m.superseded ? { ...m, superseded: true } : m)), liveMessage(targetId, turn)])
      }

      let settled = false
      let gone = false
      // Applies buffered text, then finalizes the cell if it is still live.
      const settle = (update: (m: Message) => Message) => {
        settled = true
        cancelAnimationFrame(frame.current)
        flush()
        updateLive(update)
      }
      const fail = (error: string) => settle((m) => ({ ...m, live: false, meta: { ...m.meta, error } }))

      try {
        await streamGenerate(convId, targetId, turn, attach, ctrl.signal, (ev) => {
          switch (ev.type) {
            case 'snapshot':
              starting.current.delete(key)
              pending.current.delete(key)
              updateLive((m) => ({ ...m, content: ev.content, reasoning: ev.reasoning, meta: { ...m.meta, tool_calls: ev.tools, timeline: ev.timeline ?? [] } }))
              break
            case 'tool':
              updateLive((m) => {
                const calls = m.meta.tool_calls ?? []
                const known = calls.some((c) => c.id === ev.call.id)
                return { ...m, meta: { ...m.meta, tool_calls: known ? calls.map((c) => (c.id === ev.call.id ? ev.call : c)) : [...calls, ev.call] } }
              })
              break
            case 'timeline':
              updateLive((m) => ({ ...m, meta: { ...m.meta, timeline: ev.timeline } }))
              break
            case 'done':
              settle(() => ev.message)
              break
            case 'error':
              fail(ev.error)
              break
            case 'gone':
              gone = true
              break
            default: {
              const d = pending.current.get(key) ?? { content: '', reasoning: '' }
              d[ev.type] += ev.text
              pending.current.set(key, d)
              if (!frame.current) frame.current = requestAnimationFrame(flush)
            }
          }
        })
        // Ended without a result: it finished before we attached, or the connection dropped mid-answer.
        // Either way the server has the truth.
        if (!settled && !ctrl.signal.aborted) scheduleSync(gone ? 0 : 1000)
      } catch (e) {
        if (ctrl.signal.aborted) return // we left the conversation; nothing to update
        if (e instanceof ApiError && e.status !== 409) fail(e.message) // the server refused to start it
        else scheduleSync(2000) // offline, or already running: catch up from the server
      } finally {
        starting.current.delete(key)
        streams.current.delete(key)
      }
    },
    [convId, flush, scheduleSync],
  )
  const generate = useCallback((targetId: number, turn: number) => void watch(targetId, turn, false), [watch])

  /** Loads the conversation from the server and attaches to whatever it is still generating. */
  const sync = useCallback(async () => {
    window.clearTimeout(syncTimer.current)
    // A generation we just requested is not on the server yet; syncing now would drop its placeholder.
    if (starting.current.size > 0) return scheduleSync(500)
    try {
      const d = await api<ConvDetail>('GET', `/api/conversations/${convId}`)
      if (!alive.current) return
      setConv(d.conversation)
      setTargets(d.targets)
      setMessages((prev) => {
        const live = new Map(prev.filter((m) => m.live && m.target_id != null).map((m) => [cellKey(m.target_id!, m.turn), m]))
        // Keep the text already received for answers that are still running.
        return [...d.messages, ...d.running.map((r) => live.get(cellKey(r.target_id, r.turn)) ?? liveMessage(r.target_id, r.turn))]
      })
      for (const r of d.running) void watch(r.target_id, r.turn, true)
    } catch (e) {
      if (!alive.current) return
      if (e instanceof ApiError) setLoadError(e.message) // the server answered: deleted, or no longer shared
      else scheduleSync(3000) // offline: keep showing the cached copy and try again
    }
  }, [convId, watch, scheduleSync])
  syncRef.current = sync

  useEffect(() => {
    alive.current = true
    void sync()
    // Coming back (network restored, tab shown again) is when the server may have moved on without us.
    const resync = () => document.visibilityState === 'visible' && void syncRef.current()
    window.addEventListener('online', resync)
    document.addEventListener('visibilitychange', resync)
    const active = streams.current
    return () => {
      alive.current = false
      window.removeEventListener('online', resync)
      document.removeEventListener('visibilitychange', resync)
      window.clearTimeout(syncTimer.current)
      // Leaving only stops watching: the server finishes the answers and they are here on return.
      for (const ctrl of active.values()) ctrl.abort()
      cancelAnimationFrame(frame.current)
    }
  }, [sync])

  const { syncToken } = props
  const seenToken = useRef(syncToken)
  useEffect(() => {
    if (seenToken.current !== syncToken) {
      seenToken.current = syncToken
      void syncRef.current()
    }
  }, [syncToken])

  const streaming = useMemo(() => messages.some((m) => m.live), [messages])
  // The sidebar marks conversations that are generating; tell it when this one starts or stops.
  const { onListChanged } = props
  useEffect(() => {
    if (conv) onListChanged()
  }, [streaming, conv != null, onListChanged]) // eslint-disable-line react-hooks/exhaustive-deps -- only when it starts or stops

  // Cache the conversation whenever it is at rest, so the next open is instant.
  useEffect(() => {
    if (conv && !streaming) cache.setConversation(me.id, { conversation: conv, targets, messages, running: [] })
  }, [me.id, conv, targets, messages, streaming])

  // byCell: the current answer per (target, turn). versions: how many answers exist there, including superseded ones.
  const { byCell, versions } = useMemo(() => {
    const byCell = new Map<string, Message>()
    const versions = new Map<string, number>()
    for (const m of messages) {
      if (m.target_id == null) continue
      const key = cellKey(m.target_id, m.turn)
      versions.set(key, (versions.get(key) ?? 0) + 1)
      if (!m.superseded) byCell.set(key, m)
    }
    return { byCell, versions }
  }, [messages])
  const userTurns = useMemo(() => messages.filter((m) => m.role === 'user'), [messages])
  const showHistory = useCallback((targetId: number, turn: number) => setHistory({ targetId, turn }), [])

  if (loadError) {
    return (
      <>
        <PageHeader>
          <h1 className="font-medium">對話</h1>
        </PageHeader>
        <Empty className="flex-1">
          <EmptyHeader>
            <EmptyTitle>無法開啟對話</EmptyTitle>
            <EmptyDescription>{loadError}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      </>
    )
  }
  if (!conv) {
    return (
      <>
        <PageHeader>
          <Spinner />
        </PageHeader>
      </>
    )
  }

  const usableTargets = targets.filter((t) => t.usable)
  const columns = { gridTemplateColumns: `repeat(${Math.max(targets.length, 1)}, minmax(0, 1fr))` }

  async function patch(body: Partial<Pick<Conversation, 'title' | 'system_prompt' | 'params' | 'shared' | 'tool_ids'>>) {
    const updated = await attempt(() => api<Conversation>('PATCH', `/api/conversations/${convId}`, body))
    if (updated) {
      setConv(updated)
      if (body.title !== undefined || body.shared !== undefined) props.onListChanged()
      if (body.tool_ids !== undefined) localStorage.setItem(LAST_TOOLS_KEY, JSON.stringify(body.tool_ids))
    }
  }

  // Shown while the conversation is still empty: the moment to pick who the models should be.
  const startSoul = (
    <Field>
      <FieldLabel htmlFor="start-soul">這個對話的人設</FieldLabel>
      <SoulSelect id="start-soul" souls={props.souls} systemPrompt={conv.system_prompt} onChange={(system_prompt) => void patch({ system_prompt })} />
      <FieldDescription>
        人設就是 system prompt，選了之後仍可在「參數」裡微調。
        {props.souls.length === 0 && (
          <>
            {' '}
            還沒有人設，
            <Button variant="link" className="h-auto p-0" onClick={props.onOpenSettings}>
              到設定新增
            </Button>
            。
          </>
        )}
      </FieldDescription>
    </Field>
  )

  async function send(content: string, images: string[]): Promise<boolean> {
    const res = await attempt(() =>
      api<{ message: Message; title: string }>('POST', `/api/conversations/${convId}/messages`, { content, images }),
    )
    if (!res) return false
    setMessages((list) => [...list, res.message])
    setConv((c) => c && { ...c, title: res.title })
    props.onListChanged()
    void Promise.all(usableTargets.map((t) => watch(t.id, res.message.turn, false))).then(props.onListChanged)
    return true
  }

  // Stopping is a request to the server; the answer then arrives through the stream, marked as stopped.
  const stopCell = (m: Message) => attempt(() => api('POST', `/api/conversations/${convId}/generate/stop`, { target_id: m.target_id, turn: m.turn }))
  function stopAll() {
    for (const m of messages) if (m.live) void stopCell(m)
  }

  async function addTargets(endpointId: number, models: string[]) {
    setPicker(false)
    for (const model of models) {
      const t = await attempt(() => api<Target>('POST', `/api/conversations/${convId}/targets`, { endpoint_id: endpointId, model }))
      if (!t) break
      setTargets((list) => [...list, t])
    }
  }

  async function setThinking(t: Target, options: ThinkingOptions) {
    const saved = await attempt(() => api<ThinkingOptions>('PATCH', `/api/conversations/${convId}/targets/${t.id}`, options))
    if (saved) setTargets((list) => list.map((x) => (x.id === t.id ? { ...x, ...saved } : x)))
  }

  async function removeTarget(t: Target) {
    const hasAnswers = messages.some((m) => m.target_id === t.id)
    if (
      hasAnswers &&
      !(await confirm({
        title: `移除「${t.model}」？`,
        description: '它在這個對話中的所有回應與速度紀錄會一併刪除。',
        action: '移除',
        destructive: true,
      }))
    )
      return
    for (const m of messages) if (m.live && m.target_id === t.id) await stopCell(m)
    for (const [key, ctrl] of streams.current) if (key.startsWith(`${t.id}:`)) ctrl.abort()
    if (await attempt(() => api('DELETE', `/api/conversations/${convId}/targets/${t.id}`))) {
      setTargets((list) => list.filter((x) => x.id !== t.id))
      setMessages((list) => list.filter((m) => m.target_id !== t.id))
    }
  }

  // Saves this turn's prompt with every model's current answer; the same text saved again adds to the same entry.
  async function bookmark(um: Message) {
    const res = await attempt(() =>
      api<{ prompt: { id: number }; merged: boolean; added_outputs: number }>('POST', '/api/prompts', { conversation_id: convId, turn: um.turn }),
    )
    if (!res) return
    const what = res.added_outputs > 0 ? `與 ${res.added_outputs} 個模型的回應` : ''
    toast(res.merged ? `提示詞庫裡已有這段提示詞${res.added_outputs > 0 ? `，已加入 ${res.added_outputs} 個新回應` : '，沒有新的回應可加入'}` : `已收藏提示詞${what}`, {
      action: { label: '查看', onClick: () => (location.hash = `#/prompts/${res.prompt.id}`) },
    })
  }

  async function copyAll() {
    await copyText(conversationMarkdown({ conversation: conv!, targets, messages, running: [] }))
    notify('已複製整個對話（Markdown）')
  }

  async function fork() {
    const d = await attempt(() => api<ConvDetail>('POST', `/api/conversations/${convId}/fork`))
    if (d) {
      props.onListChanged()
      props.onOpen(d.conversation.id)
    }
  }

  async function remove() {
    if (!(await confirm({ title: `刪除對話「${conv!.title}」？`, description: '刪除後無法復原。', action: '刪除', destructive: true }))) return
    if (await attempt(() => api('DELETE', `/api/conversations/${convId}`))) props.onDeleted()
  }

  const sendBlocked =
    targets.length === 0 ? '請先新增至少一個模型' : usableTargets.length === 0 ? '這個對話的端點都無法使用，請新增模型' : ''
  const historyVersions = history ? messages.filter((m) => m.target_id === history.targetId && m.turn === history.turn) : []

  return (
    <div className="flex h-full min-h-0 flex-col">
      <PageHeader>
        {mine ? (
          <Input
            key={conv.title}
            defaultValue={conv.title}
            aria-label="對話標題"
            className="h-8 min-w-32 flex-1 border-transparent bg-transparent font-medium shadow-none hover:border-input md:max-w-md dark:bg-transparent"
            onBlur={(e) => e.target.value.trim() && e.target.value !== conv.title && void patch({ title: e.target.value })}
            onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.blur()}
          />
        ) : (
          <h1 className="truncate font-medium">{conv.title}</h1>
        )}
        {!mine && <Badge variant="secondary">由 {conv.owner} 共用 · 唯讀</Badge>}
        <div className="flex-1" />
        {mine && (
          <div className="flex items-center gap-2" title="共用後，所有登入的使用者都能檢視並複製這個對話">
            <Switch id="conv-shared" checked={conv.shared} onCheckedChange={(shared) => void patch({ shared })} />
            <Label htmlFor="conv-shared">共用</Label>
          </div>
        )}
        <Button variant={showParams ? 'secondary' : 'outline'} size="sm" onClick={() => setShowParams(!showParams)} aria-pressed={showParams}>
          <SlidersHorizontalIcon /> 參數
        </Button>
        {mine && (
          <Button variant="outline" size="sm" onClick={() => setPicker(true)}>
            <PlusIcon /> 新增模型
          </Button>
        )}
        {targets.length > 0 && (
          <IconButton
            label={timelineOpen && !isMobile ? '收合時間軸' : '展開時間軸'}
            variant={timelineOpen && !isMobile ? 'secondary' : 'ghost'}
            size="icon-sm"
            aria-pressed={isMobile ? undefined : timelineOpen}
            onClick={toggleTimeline}
          >
            <ListTreeIcon />
          </IconButton>
        )}
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon-sm" aria-label="更多操作">
              <EllipsisIcon />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuGroup>
              {conv.shared && (
                <DropdownMenuItem onSelect={() => void copyText(location.href).then(() => notify('已複製連結'))}>
                  <LinkIcon /> 複製連結
                </DropdownMenuItem>
              )}
              <DropdownMenuItem onSelect={() => void fork()}>
                <CopyPlusIcon /> 複製成我的新對話
              </DropdownMenuItem>
            </DropdownMenuGroup>
            {mine && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuGroup>
                  <DropdownMenuItem variant="destructive" onSelect={() => void remove()}>
                    <Trash2Icon /> 刪除對話
                  </DropdownMenuItem>
                </DropdownMenuGroup>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </PageHeader>

      {viewImage && <ImageViewer id={viewImage} onClose={() => setViewImage(null)} />}

      {showParams && <ParamsPanel conv={conv} souls={props.souls} editable={mine} onSave={(body) => void patch(body)} />}

      {targets.length === 0 ? (
        <Empty className="flex-1">
          <EmptyHeader>
            <EmptyTitle>這個對話還沒有模型</EmptyTitle>
            <EmptyDescription>加入一個或多個模型，同一個問題會同時送給它們並排比較。</EmptyDescription>
          </EmptyHeader>
          {mine && (
            <EmptyContent>
              <Button onClick={() => setPicker(true)}>
                <PlusIcon /> 新增模型
              </Button>
              {messages.length === 0 && startSoul}
            </EmptyContent>
          )}
        </Empty>
      ) : (
        <MessageScrollerProvider autoScroll defaultScrollPosition="end">
        <div className="flex min-h-0 flex-1">
        <div className="min-h-0 min-w-0 flex-1 overflow-x-auto">
          <div className="flex h-full flex-col" style={{ minWidth: targets.length * COLUMN_MIN_WIDTH }}>
            <div className="grid shrink-0 gap-3 border-b px-4 py-2" style={columns}>
              {targets.map((t) => (
                <div key={t.id} className="flex min-w-0 items-start gap-1">
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-sm font-medium" title={t.model}>
                      {t.model}
                    </div>
                    <div className={cn('truncate text-xs', t.usable ? 'text-muted-foreground' : 'text-destructive')}>
                      {t.usable ? t.endpoint_name : t.endpoint_id == null ? '端點已刪除' : `${t.endpoint_name}（無使用權限）`}
                    </div>
                  </div>
                  <ThinkingControl target={t} editable={mine} onSave={(options) => void setThinking(t, options)} />
                  {mine && (
                    <IconButton label={`移除 ${t.model}`} size="icon-xs" onClick={() => void removeTarget(t)}>
                      <XIcon />
                    </IconButton>
                  )}
                </div>
              ))}
            </div>
              <MessageScroller className="min-h-0 flex-1">
                <MessageScrollerViewport>
                  <MessageScrollerContent className="gap-6 p-4">
                    {userTurns.length === 0 && (
                      <Empty>
                        <EmptyHeader>
                          <EmptyDescription>{mine ? '在下方輸入訊息，所有模型會同時回答。' : '這個對話還沒有訊息。'}</EmptyDescription>
                        </EmptyHeader>
                        {mine && (
                          <EmptyContent>
                            {startSoul}
                          </EmptyContent>
                        )}
                      </Empty>
                    )}
                    {userTurns.map((um) => (
                      <MessageScrollerItem key={um.id} messageId={String(um.turn)} className="flex flex-col gap-3">
                        <MessageRow className="sticky left-4 w-fit max-w-[min(48rem,calc(100vw-4rem))]">
                          <MessageContent>
                            {um.images.length > 0 && (
                              <AttachmentGroup>
                                {um.images.map((id) => (
                                  <Attachment key={id} orientation="vertical">
                                    <AttachmentMedia variant="image">
                                      <img src={`/api/images/${id}`} alt="附加的圖片" />
                                    </AttachmentMedia>
                                    <AttachmentTrigger aria-label="放大圖片" className="cursor-zoom-in" onClick={() => setViewImage(id)} />
                                  </Attachment>
                                ))}
                              </AttachmentGroup>
                            )}
                            {um.content && (
                              <div className="group/user flex max-w-full items-end gap-1">
                                <Bubble variant="secondary" className="max-w-full min-w-0">
                                  <BubbleContent className="whitespace-pre-wrap">{um.content}</BubbleContent>
                                </Bubble>
                                <div className="flex shrink-0 opacity-0 transition-opacity group-focus-within/user:opacity-100 group-hover/user:opacity-100">
                                  <CopyButton value={um.content} label="複製訊息" size="icon-xs" />
                                  <IconButton label="收藏到提示詞庫（連同各模型的回應）" size="icon-xs" onClick={() => void bookmark(um)}>
                                    <BookmarkPlusIcon />
                                  </IconButton>
                                </div>
                              </div>
                            )}
                          </MessageContent>
                        </MessageRow>
                        <div className="grid items-start gap-3" style={columns}>
                          {targets.map((t) => (
                            <Cell
                              key={t.id}
                              msg={byCell.get(cellKey(t.id, um.turn))}
                              targetId={t.id}
                              turn={um.turn}
                              versions={versions.get(cellKey(t.id, um.turn)) ?? 0}
                              canGenerate={mine && t.usable}
                              flash={flash === cellKey(t.id, um.turn)}
                              onGenerate={generate}
                              onDetail={setDetail}
                              onHistory={showHistory}
                            />
                          ))}
                        </div>
                      </MessageScrollerItem>
                    ))}
                    {userTurns.length > 0 && !streaming && (
                      <div className="sticky left-4 w-fit">
                        <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={() => void copyAll()}>
                          <ClipboardCopyIcon /> 複製整個對話
                        </Button>
                      </div>
                    )}
                  </MessageScrollerContent>
                </MessageScrollerViewport>
                <MessageScrollerButton aria-label="捲動到最新訊息" />
              </MessageScroller>
          </div>
        </div>
        {isMobile ? (
          <Sheet open={timelineSheet} onOpenChange={setTimelineSheet}>
            <SheetContent side="right" className="w-80 gap-0">
              <SheetHeader>
                <SheetTitle>時間軸</SheetTitle>
                <SheetDescription>每一輪提問，以及各模型回答的過程。</SheetDescription>
              </SheetHeader>
              <ChatTimeline turns={userTurns} targets={targets} byCell={byCell} open onJump={flashCell} onNavigate={() => setTimelineSheet(false)} />
            </SheetContent>
          </Sheet>
        ) : (
          <aside className={cn('flex shrink-0 flex-col border-l transition-[width] duration-200', timelineOpen ? 'w-72' : 'w-11')} aria-label="時間軸">
            <ChatTimeline turns={userTurns} targets={targets} byCell={byCell} open={timelineOpen} onJump={flashCell} />
          </aside>
        )}
        </div>
        </MessageScrollerProvider>
      )}

      {mine ? (
        <Composer
          blocked={sendBlocked}
          streaming={streaming}
          tools={props.tools}
          toolIds={conv.tool_ids}
          onToolsChange={(tool_ids) => void patch({ tool_ids })}
          onOpenSettings={props.onOpenSettings}
          onSend={send}
          onStop={stopAll}
          draft={draft}
        />
      ) : (
        <div className="flex flex-wrap items-center justify-center gap-3 border-t bg-muted/50 px-4 py-3 text-sm">
          這是 {conv.owner} 共用的對話，僅供檢視。
          <Button onClick={() => void fork()}>
            <CopyPlusIcon /> 複製成我的對話並接續提問
          </Button>
        </div>
      )}

      {picker && (
        <TargetPicker
          endpoints={props.endpoints}
          onPick={(id, models) => void addTargets(id, models)}
          onClose={() => setPicker(false)}
          onOpenSettings={() => {
            setPicker(false)
            props.onOpenSettings()
          }}
        />
      )}

      <Dialog open={history != null} onOpenChange={(open) => !open && setHistory(null)}>
        <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>這一格的生成紀錄</DialogTitle>
            <DialogDescription>每次重新生成都會保留先前的回應。後續對話只會帶入「目前採用」的那一次。</DialogDescription>
          </DialogHeader>
          <Accordion type="multiple" defaultValue={historyVersions.filter((m) => !m.superseded).map((m) => String(m.id))}>
            {historyVersions.map((m, i) => (
              <AccordionItem key={m.id} value={String(m.id)}>
                <AccordionTrigger>
                  <span className="flex flex-wrap items-center gap-2 text-left">
                    <span className="font-medium">第 {i + 1} 次</span>
                    {!m.superseded && <Badge>目前採用</Badge>}
                    <span className="text-xs font-normal text-muted-foreground">
                      {new Date(m.created_at).toLocaleString()} · {metrics(m) || (m.live ? '生成中' : '沒有計時資料')}
                    </span>
                  </span>
                </AccordionTrigger>
                <AccordionContent className="flex flex-col gap-2">
                  {m.content && <Response text={m.content} />}
                  {m.meta.error && <ErrorAlert message={m.meta.error} />}
                </AccordionContent>
              </AccordionItem>
            ))}
          </Accordion>
        </DialogContent>
      </Dialog>

      <Dialog open={detail != null} onOpenChange={(open) => !open && setDetail(null)}>
        <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>回應詳細資料</DialogTitle>
            <DialogDescription>{detail && (metrics(detail) || '沒有計時資料')}</DialogDescription>
          </DialogHeader>
          {detail && (
            <div className="flex min-w-0 flex-col gap-3">
              {props.onOpenRequestLog && detail.meta.log_id != null && (
                <div>
                  <Button variant="outline" size="sm" onClick={() => props.onOpenRequestLog!(detail.meta.log_id!)}>
                    <FileSearchIcon /> 檢視原始請求與回應（管理員）
                  </Button>
                </div>
              )}
              <CodeView title="中繼資料" language="json" value={JSON.stringify(detail.meta, null, 2)} />
              {detail.reasoning && <CodeView title="思考過程（原始文字）" value={detail.reasoning} />}
              <CodeView title="回應（原始文字）" value={detail.content || '（空白）'} />
            </div>
          )}
        </DialogContent>
      </Dialog>
    </div>
  )
}

function ErrorAlert({ message }: { message: string }) {
  return (
    <Alert variant="destructive">
      <CircleAlertIcon />
      <AlertDescription className="break-words whitespace-pre-wrap">{message}</AlertDescription>
    </Alert>
  )
}

/** One web search the model made: the query, and the results it was given as a collapsible list of links. */
function ToolCallView({ call }: { call: ToolCall }) {
  const label = (
    <>
      <GlobeIcon className="size-4 shrink-0" />
      <span className="min-w-0 truncate">搜尋「{call.query || '…'}」</span>
    </>
  )
  if (call.status === 'running') {
    return (
      <div className="flex items-center gap-2 text-sm text-muted-foreground">
        {label}
        <Spinner />
      </div>
    )
  }
  if (call.status === 'error') {
    return (
      <div className="flex flex-col gap-1 text-sm text-muted-foreground">
        <div className="flex items-center gap-2">{label}</div>
        <p className="text-xs text-destructive">搜尋失敗：{call.error}</p>
      </div>
    )
  }
  const results = call.results ?? []
  return (
    <Sources className="mb-0 text-sm text-muted-foreground">
      <SourcesTrigger count={results.length} className="max-w-full">
        {label}
        <span className="shrink-0 text-xs">{results.length} 筆結果</span>
        <ChevronDownIcon className="size-4 shrink-0" />
      </SourcesTrigger>
      <SourcesContent className="w-full">
        {results.map((r, i) => (
          <Source key={i} href={r.url} title={r.title} className="flex min-w-0 flex-col gap-0.5 rounded-md px-2 py-1 hover:bg-muted">
            <span className="truncate font-medium text-foreground">{r.title || r.url}</span>
            <span className="truncate text-xs">{r.site || new URL(r.url).hostname}{r.date ? ` · ${r.date.slice(0, 10)}` : ''}</span>
            {r.snippet && <span className="line-clamp-2 text-xs">{r.snippet}</span>}
          </Source>
        ))}
      </SourcesContent>
    </Sources>
  )
}

const thinkingLabel = (isStreaming: boolean) => (isStreaming ? <Shimmer duration={1.5}>思考中…</Shimmer> : '思考過程')

const Cell = memo(function Cell(props: {
  msg: Message | undefined
  targetId: number
  turn: number
  versions: number
  canGenerate: boolean
  /** Outlined for a moment: it was just jumped to. */
  flash?: boolean
  onGenerate: (targetId: number, turn: number) => void
  onDetail: (m: Message) => void
  onHistory: (targetId: number, turn: number) => void
}) {
  const { msg, targetId, turn, canGenerate } = props
  if (!msg) {
    return (
      <Card size="sm" className="min-h-20 items-center justify-center bg-transparent ring-0 outline-1 outline-border outline-dashed">
        {canGenerate ? (
          <Button variant="outline" size="sm" onClick={() => props.onGenerate(targetId, turn)}>
            <SparklesIcon /> 生成回應
          </Button>
        ) : (
          <span className="text-sm text-muted-foreground">沒有回應</span>
        )}
      </Card>
    )
  }
  return (
    <Card size="sm" className={cn('min-w-0 transition-shadow duration-300', msg.live && 'ring-ring', props.flash && 'ring-2 ring-primary')} data-live={msg.live || undefined}>
      <CardContent className="flex min-w-0 flex-col gap-2">
        {msg.reasoning && (
          <Reasoning isStreaming={!!msg.live && !msg.content} className="mb-0">
            <ReasoningTrigger getThinkingMessage={thinkingLabel} />
            <ReasoningContent>{msg.reasoning}</ReasoningContent>
          </Reasoning>
        )}
        {msg.meta.tool_calls?.map((call) => <ToolCallView key={call.id} call={call} />)}
        {msg.content ? (
          <Response text={msg.content} streaming={!!msg.live} />
        ) : msg.live ? (
          !msg.reasoning && !msg.meta.tool_calls?.length && <Shimmer duration={1.5}>等待回應…</Shimmer>
        ) : (
          !msg.meta.error && <span className="text-muted-foreground">（空白回應）</span>
        )}
        {msg.meta.error && <ErrorAlert message={msg.meta.error} />}
      </CardContent>
      {!msg.live && (
        <CardFooter className="flex-wrap gap-x-2 gap-y-1 border-t py-2 text-xs text-muted-foreground">
          <span className="min-w-0 flex-1 tabular-nums">{metrics(msg)}</span>
          <span className="flex items-center">
            {msg.content && <CopyButton value={msg.content} label="複製回應（Markdown）" size="icon-xs" />}
            <IconButton label="詳細資料" size="icon-xs" onClick={() => props.onDetail(msg)}>
              <InfoIcon />
            </IconButton>
            {props.versions > 1 && (
              <IconButton label={`生成紀錄（${props.versions}）`} size="xs" onClick={() => props.onHistory(targetId, turn)}>
                <HistoryIcon /> {props.versions}
              </IconButton>
            )}
            {canGenerate && (
              <IconButton label="重新生成" size="icon-xs" onClick={() => props.onGenerate(targetId, turn)}>
                <RefreshCwIcon />
              </IconButton>
            )}
          </span>
        </CardFooter>
      )}
    </Card>
  )
})

/** Common reasoning_effort values, offered as suggestions; which ones work depends on the server and model. */
const EFFORTS = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']
const THINKING_DEFAULT = 'default'

/** What a column's thinking options are, in a few words; empty when both are left to the server. */
function thinkingSummary(t: Partial<ThinkingOptions>) {
  return [t.reasoning_effort, t.thinking === 'on' ? '思考開' : t.thinking === 'off' ? '思考關' : ''].filter(Boolean).join(' · ')
}

/** Per-column control of how hard the model thinks. Servers differ on the knob, so both are offered. */
export function ThinkingControl(props: {
  target: Pick<Target, 'id' | 'model' | 'reasoning_effort' | 'thinking'>
  editable: boolean
  onSave: (options: ThinkingOptions) => void
}) {
  const { target: t, editable } = props
  // Conversations cached by an earlier version have targets without these fields.
  const saved: ThinkingOptions = { reasoning_effort: t.reasoning_effort ?? '', thinking: t.thinking ?? '' }
  const [effort, setEffort] = useState(saved.reasoning_effort)
  useEffect(() => setEffort(saved.reasoning_effort), [saved.reasoning_effort])
  const summary = thinkingSummary(saved)
  if (!editable && !summary) return null

  function save(next: ThinkingOptions) {
    next = { ...next, reasoning_effort: next.reasoning_effort.trim().toLowerCase() }
    if (next.reasoning_effort !== saved.reasoning_effort || next.thinking !== saved.thinking) props.onSave(next)
  }
  const listId = `efforts-${t.id}`

  return (
    <Popover onOpenChange={(open) => !open && save({ ...saved, reasoning_effort: effort })}>
      <PopoverTrigger asChild>
        <Button
          variant="ghost"
          size="xs"
          className={cn('shrink-0 gap-1 px-1.5', !summary && 'text-muted-foreground')}
          aria-label={`${t.model} 的思考設定${summary ? `：${summary}` : ''}`}
          title="思考設定"
        >
          <BrainIcon />
          {summary && <span className="max-w-24 truncate text-xs">{summary}</span>}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-64 gap-3">
        <Field>
          <FieldLabel htmlFor={`effort-${t.id}`}>思考強度</FieldLabel>
          <Input
            id={`effort-${t.id}`}
            list={listId}
            value={effort}
            disabled={!editable}
            maxLength={32}
            autoComplete="off"
            placeholder="預設"
            onChange={(e) => setEffort(e.target.value)}
            onBlur={() => save({ ...saved, reasoning_effort: effort })}
            onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.blur()}
          />
          <datalist id={listId}>
            {EFFORTS.map((v) => (
              <option key={v} value={v} />
            ))}
          </datalist>
          <FieldDescription>以 reasoning_effort 送出（格式可在端點設定中更改）。可用的值依端點與模型而定，也可以自行輸入。</FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor={`thinking-${t.id}`}>思考開關</FieldLabel>
          <Select
            value={saved.thinking || THINKING_DEFAULT}
            disabled={!editable}
            onValueChange={(v) => save({ reasoning_effort: effort, thinking: v === THINKING_DEFAULT ? '' : (v as 'on' | 'off') })}
          >
            <SelectTrigger id={`thinking-${t.id}`}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={THINKING_DEFAULT}>預設</SelectItem>
              <SelectItem value="on">開啟</SelectItem>
              <SelectItem value="off">關閉</SelectItem>
            </SelectContent>
          </Select>
          <FieldDescription>以 chat_template_kwargs 的 enable_thinking 與 thinking 送出，適用 llama.cpp 與 vLLM。</FieldDescription>
        </Field>
        <FieldDescription>留空或「預設」的項目不會送出。變更會套用到之後的回應。</FieldDescription>
      </PopoverContent>
    </Popover>
  )
}

function ParamsPanel(props: {
  conv: Conversation
  souls: Soul[]
  editable: boolean
  onSave: (body: { system_prompt: string; params: Params }) => void
}) {
  const { conv, editable } = props
  const str = (v: number | null | undefined) => (v == null ? '' : String(v))
  const [system, setSystem] = useState(conv.system_prompt)
  // The prompt also changes from outside this panel, when a soul is picked.
  useEffect(() => setSystem(conv.system_prompt), [conv.system_prompt])
  const [temperature, setTemperature] = useState(str(conv.params.temperature))
  const [topP, setTopP] = useState(str(conv.params.top_p))
  const [maxTokens, setMaxTokens] = useState(str(conv.params.max_tokens))

  const num = (s: string) => (s.trim() === '' || Number.isNaN(Number(s)) ? null : Number(s))
  function save() {
    if (!editable) return
    const maxT = num(maxTokens)
    props.onSave({
      system_prompt: system,
      params: { temperature: num(temperature), top_p: num(topP), max_tokens: maxT == null ? null : Math.round(maxT) },
    })
  }

  return (
    <div className="flex shrink-0 flex-col gap-2 border-b bg-muted/40 px-4 py-3">
      <div className="flex flex-wrap items-start gap-4">
        <Field className="min-w-64 flex-1">
          <div className="flex items-center justify-between gap-2">
            <FieldLabel htmlFor="p-system">System prompt</FieldLabel>
            <SoulSelect
              souls={props.souls}
              systemPrompt={conv.system_prompt}
              disabled={!editable}
              onChange={(system_prompt) => props.onSave({ system_prompt, params: conv.params })}
              className="h-7 w-48"
            />
          </div>
          <Textarea id="p-system" rows={3} value={system} disabled={!editable} onChange={(e) => setSystem(e.target.value)} onBlur={save} placeholder="（無）" />
        </Field>
        <Field className="w-28">
          <FieldLabel htmlFor="p-temperature">temperature</FieldLabel>
          <Input id="p-temperature" type="number" step="0.1" min="0" max="2" value={temperature} disabled={!editable} onChange={(e) => setTemperature(e.target.value)} onBlur={save} placeholder="預設" />
        </Field>
        <Field className="w-28">
          <FieldLabel htmlFor="p-top-p">top_p</FieldLabel>
          <Input id="p-top-p" type="number" step="0.05" min="0" max="1" value={topP} disabled={!editable} onChange={(e) => setTopP(e.target.value)} onBlur={save} placeholder="預設" />
        </Field>
        <Field className="w-28">
          <FieldLabel htmlFor="p-max-tokens">max_tokens</FieldLabel>
          <Input id="p-max-tokens" type="number" step="1" min="1" value={maxTokens} disabled={!editable} onChange={(e) => setMaxTokens(e.target.value)} onBlur={save} placeholder="預設" />
        </Field>
      </div>
      <FieldDescription>留空的參數不會送出，由端點使用自己的預設值。變更會套用到之後的回應。</FieldDescription>
    </div>
  )
}

function Composer(props: {
  blocked: string
  streaming: boolean
  tools: Tool[]
  toolIds: number[]
  onToolsChange: (toolIds: number[]) => void
  onOpenSettings: () => void
  onSend: (content: string, images: string[]) => Promise<boolean>
  onStop: () => void
  /** Text to start with (a prompt chosen from the library). */
  draft: string
}) {
  const [text, setText] = useState(props.draft)
  const [images, setImages] = useState<string[]>([])
  const [viewImage, setViewImage] = useState<string | null>(null)
  const [uploading, setUploading] = useState(0)
  const [sending, setSending] = useState(false)
  const fileInput = useRef<HTMLInputElement>(null)
  const isMobile = useIsMobile()

  async function addFiles(files: Iterable<File>) {
    for (const file of files) {
      if (!file.type.startsWith('image/')) {
        notify('只能附加圖片檔')
        continue
      }
      setUploading((n) => n + 1)
      const id = await attempt(() => uploadImage(file))
      setUploading((n) => n - 1)
      if (id) setImages((list) => [...list, id])
    }
  }

  const activeTools = props.tools.filter((t) => props.toolIds.includes(t.id))
  const canSend = !props.blocked && !props.streaming && !sending && uploading === 0 && (text.trim() !== '' || images.length > 0)

  async function submit() {
    if (!canSend) return
    // Clear right away so anything typed while the request is in flight is not wiped afterwards.
    const sentText = text
    const sentImages = images
    setText('')
    setImages([])
    setSending(true)
    const ok = await props.onSend(sentText, sentImages)
    setSending(false)
    if (!ok) {
      setText((current) => current || sentText)
      setImages((current) => (current.length > 0 ? current : sentImages))
    }
  }

  function onKeyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    // isComposing: Enter is confirming an IME candidate (e.g. 注音), not sending.
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      void submit()
    }
  }

  function onPaste(e: ClipboardEvent<HTMLTextAreaElement>) {
    const files = [...e.clipboardData.files].filter((f) => f.type.startsWith('image/'))
    if (files.length > 0) {
      e.preventDefault()
      void addFiles(files)
    }
  }

  function onDrop(e: DragEvent<HTMLDivElement>) {
    if (e.dataTransfer.files.length === 0) return
    e.preventDefault()
    void addFiles([...e.dataTransfer.files])
  }

  return (
    <div className="shrink-0 px-4 pt-1 pb-4" onDrop={onDrop} onDragOver={(e) => e.preventDefault()}>
      {viewImage && <ImageViewer id={viewImage} onClose={() => setViewImage(null)} />}
      <InputGroup>
        {(images.length > 0 || uploading > 0) && (
          <InputGroupAddon align="block-start">
            <AttachmentGroup>
              {images.map((id) => (
                <Attachment key={id} orientation="vertical">
                  <AttachmentMedia variant="image">
                    <img src={`/api/images/${id}`} alt="待送出的圖片" />
                  </AttachmentMedia>
                  <AttachmentTrigger aria-label="放大圖片" className="cursor-zoom-in" onClick={() => setViewImage(id)} />
                  <AttachmentActions>
                    <AttachmentAction variant="secondary" className="rounded-full shadow-sm" aria-label="移除圖片" onClick={() => setImages((list) => list.filter((x) => x !== id))}>
                      <XIcon />
                    </AttachmentAction>
                  </AttachmentActions>
                </Attachment>
              ))}
              {uploading > 0 && (
                <span className="flex items-center gap-2 text-xs text-muted-foreground">
                  <Spinner /> 上傳中…
                </span>
              )}
            </AttachmentGroup>
          </InputGroupAddon>
        )}
        <InputGroupTextarea
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={onKeyDown}
          onPaste={onPaste}
          placeholder={props.blocked || (isMobile ? '輸入訊息' : '輸入訊息，Enter 送出，Shift+Enter 換行')}
          disabled={!!props.blocked}
          className="max-h-60 min-h-10"
          autoFocus
        />
        <InputGroupAddon align="block-end">
          <InputGroupButton
            size="icon-sm"
            aria-label="附加圖片"
            title="附加圖片（也可以直接貼上或拖曳）"
            disabled={!!props.blocked}
            onClick={() => fileInput.current?.click()}
          >
            <ImagePlusIcon />
          </InputGroupButton>
          <input
            ref={fileInput}
            type="file"
            accept="image/png,image/jpeg,image/webp,image/gif"
            multiple
            hidden
            onChange={(e) => {
              if (e.target.files) void addFiles([...e.target.files])
              e.target.value = ''
            }}
          />
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <InputGroupButton
                variant={activeTools.length > 0 ? 'secondary' : 'ghost'}
                size="sm"
                aria-label="工具"
                disabled={!!props.blocked}
                // Tool names are user-chosen and can be long: the label shrinks so it never pushes 送出 out of the box.
                className="min-w-0 shrink"
              >
                <GlobeIcon /> <span className="truncate">{activeTools.length > 0 ? activeTools.map((t) => t.name).join('、') : '工具'}</span>
              </InputGroupButton>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" className="min-w-56">
              <DropdownMenuGroup>
                <DropdownMenuLabel>模型可以使用的工具</DropdownMenuLabel>
                {props.tools.map((t) => (
                  <DropdownMenuCheckboxItem
                    key={t.id}
                    checked={props.toolIds.includes(t.id)}
                    onCheckedChange={(on) => props.onToolsChange(on ? [...props.toolIds, t.id] : props.toolIds.filter((id) => id !== t.id))}
                    onSelect={(e) => e.preventDefault()}
                  >
                    {t.name}
                  </DropdownMenuCheckboxItem>
                ))}
                {props.tools.length === 0 && <DropdownMenuItem disabled>還沒有設定任何工具</DropdownMenuItem>}
              </DropdownMenuGroup>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                <DropdownMenuItem onSelect={props.onOpenSettings}>
                  <SettingsIcon /> 管理工具
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </DropdownMenuContent>
          </DropdownMenu>
          {props.streaming ? (
            <InputGroupButton variant="destructive" size="sm" className="ml-auto" onClick={props.onStop}>
              <SquareIcon /> 停止
            </InputGroupButton>
          ) : (
            // aria-disabled, not disabled: InputGroup greys out the whole box when it contains a disabled control.
            <InputGroupButton
              variant="default"
              size="sm"
              className="ml-auto aria-disabled:pointer-events-none aria-disabled:opacity-50"
              aria-disabled={!canSend}
              onClick={() => void submit()}
            >
              <ArrowUpIcon /> 送出
            </InputGroupButton>
          )}
        </InputGroupAddon>
      </InputGroup>
    </div>
  )
}

/** The tools enabled in the conversation the user last configured; the default for a new one. */
export function lastTools(): number[] {
  try {
    const ids: unknown = JSON.parse(localStorage.getItem(LAST_TOOLS_KEY) ?? '[]')
    return Array.isArray(ids) ? ids.filter((id): id is number => typeof id === 'number') : []
  } catch {
    return []
  }
}

const draftKey = (convId: string) => `lmg:draft:${convId}`
/** Leaves text for a conversation's input box, to be picked up when that conversation opens. */
export const setDraft = (convId: string, text: string) => sessionStorage.setItem(draftKey(convId), text)
const readDraft = (convId: string) => sessionStorage.getItem(draftKey(convId)) ?? ''

export function lastTargets(): unknown[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(LAST_TARGETS_KEY) ?? '[]')
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}
