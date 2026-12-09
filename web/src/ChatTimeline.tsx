import { BrainIcon, CheckIcon, ChevronDownIcon, CircleAlertIcon, CircleSlashIcon, GlobeIcon, HourglassIcon, PenLineIcon, type LucideIcon } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'

import { Timeline, TimelineContent, TimelineDate, TimelineHeader, TimelineIndicator, TimelineItem, TimelineSeparator, TimelineTitle } from '@/components/reui/timeline'
import { useMessageScroller, useMessageScrollerScrollable, useMessageScrollerVisibility } from '@/components/ui/message-scroller'
import { Spinner } from '@/components/ui/spinner'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { IconButton } from '@/lib/app'
import { cn } from '@/lib/utils'

import type { Message, Target } from './api'

export const cellKey = (targetId: number, turn: number) => `${targetId}:${turn}`

const seconds = (ms: number) => `${(ms / 1000).toFixed(ms < 10_000 ? 2 : 1)}s`

interface Step {
  key: string
  icon: LucideIcon
  label: string
  /** Milliseconds after the answer was started, when that was recorded. */
  at?: number
  ms?: number
  running?: boolean
  failed?: boolean
}

/** What happened while one answer was produced, in order, ending with how it ended. */
function answerSteps(m: Message): Step[] {
  const x = m.meta
  const calls = x.tool_calls ?? []
  const steps: Step[] = []
  const tool = (key: string, id: string | undefined, timing: Partial<Step>) => {
    const c = calls.find((c) => c.id === id)
    steps.push({ key, icon: GlobeIcon, label: c ? `搜尋「${c.query || '…'}」` : '工具', ms: c?.ms, running: c?.status === 'running', failed: c?.status === 'error', ...timing })
  }
  if (x.timeline) {
    x.timeline.forEach((p, i) => {
      const timing = { at: p.at, ms: p.running ? undefined : p.ms, running: p.running }
      if (p.kind === 'tool') tool(String(i), p.tool_id, timing)
      else steps.push({ key: String(i), icon: p.kind === 'reasoning' ? BrainIcon : PenLineIcon, label: p.kind === 'reasoning' ? '思考' : '回覆', ...timing })
    })
  } else {
    // Answered before timelines were recorded: only tools were timed, and the order is the usual one.
    if (m.reasoning) steps.push({ key: 'reasoning', icon: BrainIcon, label: '思考' })
    for (const c of calls) tool(c.id, c.id, {})
    if (m.content) steps.push({ key: 'content', icon: PenLineIcon, label: '回覆' })
  }

  if (m.live) {
    if (!steps.some((s) => s.running)) steps.push({ key: 'wait', icon: HourglassIcon, label: steps.length > 0 ? '等待模型' : '等待首個輸出', running: true })
  } else if (x.error) {
    steps.push({ key: 'end', icon: CircleAlertIcon, label: '錯誤', at: x.total_ms, failed: true })
  } else if (x.aborted) {
    steps.push({ key: 'end', icon: CircleSlashIcon, label: '已中止', at: x.total_ms })
  } else {
    const tokens = x.usage?.completion_tokens
    const notes = [tokens != null && `${tokens} tokens`, x.finish_reason && x.finish_reason !== 'stop' && x.finish_reason].filter(Boolean)
    steps.push({ key: 'end', icon: CheckIcon, label: ['完成', ...notes].join(' · '), at: x.total_ms })
  }
  return steps
}

function StepRow({ step, first }: { step: Step; first: boolean }) {
  const isEnd = step.key === 'end'
  // The end row shows the total; the others how long they took.
  const time = isEnd ? step.at : step.ms
  const hint = isEnd || step.at == null ? undefined : first ? `送出後 ${seconds(step.at)} 開始（首個輸出）` : `送出後 ${seconds(step.at)} 開始`
  return (
    <li className={cn('flex items-center gap-1.5', step.failed && 'text-destructive')} title={hint}>
      <step.icon className="size-3 shrink-0" />
      <span className="min-w-0 flex-1 truncate">{step.label}</span>
      {step.running ? <Spinner className="size-3" /> : time != null && <span className="shrink-0 tabular-nums">{seconds(time)}</span>}
    </li>
  )
}

const promptLabel = (um: Message) => um.content.trim() || (um.images.length > 0 ? '（圖片）' : '（空白）')
const clock = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })

/**
 * The conversation as a timeline: a node per turn and, inside it, what each model did to answer.
 * Clicking scrolls the conversation there; scrolling the conversation moves the highlight here.
 * Closed, it is a rail of dots. Must be inside the conversation's MessageScrollerProvider.
 */
export function ChatTimeline(props: {
  turns: Message[]
  targets: Target[]
  byCell: Map<string, Message>
  open: boolean
  /** A model's answer was jumped to. */
  onJump: (targetId: number, turn: number) => void
  /** Any jump happened (used to close the sheet on small screens). */
  onNavigate?: () => void
}) {
  const { turns, targets, byCell, open } = props
  const { scrollToMessage } = useMessageScroller()
  const { visibleMessageIds } = useMessageScrollerVisibility()
  // Turns the user opened or closed by hand; the rest follow the conversation.
  const [toggled, setToggled] = useState(new Map<number, boolean>())

  // The topmost turn on screen is the current one; at the bottom that is the last turn, however much of the one before still shows.
  const atEnd = !useMessageScrollerScrollable().end
  const firstVisible = turns.findIndex((um) => visibleMessageIds.includes(String(um.turn)))
  const activeIndex = atEnd || firstVisible < 0 ? turns.length - 1 : firstVisible
  const activeTurn = turns[activeIndex]?.turn

  const activeRef = useRef<HTMLElement | null>(null)
  useEffect(() => {
    activeRef.current?.scrollIntoView({ block: 'nearest' })
  }, [activeTurn, open])

  const jump = (turn: number, targetId?: number) => {
    scrollToMessage(String(turn), { behavior: 'smooth' })
    if (targetId != null) props.onJump(targetId, turn)
    props.onNavigate?.()
  }
  const isLive = (turn: number) => targets.some((t) => byCell.get(cellKey(t.id, turn))?.live)

  if (!open) {
    return (
      <nav className="flex min-h-0 flex-1 scrollbar-none flex-col items-center overflow-y-auto py-3" aria-label="對話回合">
        {turns.map((um, i) => (
          <div key={um.id} className="flex flex-col items-center">
            {i > 0 && <span className={cn('h-2 w-0.5', i <= activeIndex ? 'bg-primary' : 'bg-primary/10')} />}
            <Tooltip>
              <TooltipTrigger asChild>
                <button
                  ref={um.turn === activeTurn ? (el) => void (activeRef.current = el) : undefined}
                  type="button"
                  aria-label={`第 ${um.turn} 輪：${promptLabel(um).slice(0, 60)}`}
                  aria-current={um.turn === activeTurn || undefined}
                  className="flex size-6 items-center justify-center rounded-full outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
                  onClick={() => jump(um.turn)}
                >
                  <span
                    className={cn(
                      'size-3 rounded-full border-2',
                      i <= activeIndex ? 'border-primary' : 'border-primary/20',
                      um.turn === activeTurn && 'bg-primary',
                      isLive(um.turn) && 'animate-pulse',
                    )}
                  />
                </button>
              </TooltipTrigger>
              <TooltipContent side="left" className="block max-w-64">
                <span className="line-clamp-3 break-words">{promptLabel(um)}</span>
              </TooltipContent>
            </Tooltip>
          </div>
        ))}
      </nav>
    )
  }

  if (turns.length === 0) return <p className="p-4 text-sm text-muted-foreground">送出訊息後，這裡會列出每一輪與各模型回答的過程。</p>

  return (
    <nav className="min-h-0 flex-1 scrollbar-thin overflow-y-auto p-3 pl-4" aria-label="對話時間軸">
      <Timeline value={activeIndex + 1}>
        {turns.map((um, i) => {
          const active = um.turn === activeTurn
          const expanded = toggled.get(um.turn) ?? (active || isLive(um.turn))
          const answers = targets.flatMap((t) => {
            const m = byCell.get(cellKey(t.id, um.turn))
            return m ? [{ t, m }] : []
          })
          return (
            <TimelineItem key={um.id} step={i + 1}>
              <TimelineHeader className="flex items-start gap-1">
                <TimelineSeparator />
                <button
                  ref={active ? (el) => void (activeRef.current = el) : undefined}
                  type="button"
                  className="min-w-0 flex-1 rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  aria-current={active || undefined}
                  onClick={() => jump(um.turn)}
                >
                  <TimelineDate dateTime={new Date(um.created_at).toISOString()}>
                    第 {um.turn} 輪 · {clock(um.created_at)}
                  </TimelineDate>
                  <TimelineTitle className={cn('line-clamp-2 break-words hover:underline', !active && 'font-normal text-muted-foreground')}>{promptLabel(um)}</TimelineTitle>
                </button>
                {answers.length > 0 && (
                  <IconButton
                    label={expanded ? '收合過程' : '展開過程'}
                    size="icon-xs"
                    aria-expanded={expanded}
                    onClick={() => setToggled((prev) => new Map(prev).set(um.turn, !expanded))}
                  >
                    <ChevronDownIcon className={cn('transition-transform', expanded && 'rotate-180')} />
                  </IconButton>
                )}
                <TimelineIndicator className={cn('bg-background', active && 'bg-primary', isLive(um.turn) && 'animate-pulse')} />
              </TimelineHeader>
              {expanded && answers.length > 0 && (
                <TimelineContent className="mt-1.5 flex flex-col gap-2 text-xs">
                  {answers.map(({ t, m }) => (
                    <div key={t.id} className="flex flex-col gap-0.5">
                      <button
                        type="button"
                        className="truncate rounded-sm text-left font-medium text-foreground outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
                        title={`${t.model}：捲動到這個回應`}
                        onClick={() => jump(um.turn, t.id)}
                      >
                        {t.model}
                      </button>
                      <ol className="flex flex-col gap-0.5">
                        {answerSteps(m).map((s, n) => (
                          <StepRow key={s.key} step={s} first={n === 0} />
                        ))}
                      </ol>
                    </div>
                  ))}
                </TimelineContent>
              )}
            </TimelineItem>
          )
        })}
      </Timeline>
    </nav>
  )
}
