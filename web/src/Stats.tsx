import { DownloadIcon, ExternalLinkIcon } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { Bar, BarChart, LabelList, XAxis, YAxis } from 'recharts'

import { PageHeader } from '@/components/page-header'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { ChartContainer, ChartTooltip, type ChartConfig } from '@/components/ui/chart'
import { Checkbox } from '@/components/ui/checkbox'
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from '@/components/ui/empty'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { notify } from '@/lib/app'
import { cn } from '@/lib/utils'

import { api, type StatRecord, type User } from './api'

type Scope = 'mine' | 'visible' | 'all'

const RANGES = [
  { value: 'all', label: '全部時間', days: 0 },
  { value: '1', label: '最近 24 小時', days: 1 },
  { value: '7', label: '最近 7 天', days: 7 },
  { value: '30', label: '最近 30 天', days: 30 },
]
const ALL_ENDPOINTS = '__all__'
const MAX_BARS = 12

/** Output speed: completion tokens over the time spent generating (after the first token). */
function tokensPerSecond(r: StatRecord): number | null {
  if (r.error || r.aborted || r.completion_tokens == null || r.total_ms == null) return null
  const seconds = (r.total_ms - (r.ttft_ms ?? 0) - (r.tool_ms ?? 0)) / 1000 // tool time is not generation time
  return seconds > 0 ? r.completion_tokens / seconds : null
}
function ttftSeconds(r: StatRecord): number | null {
  return r.error || r.ttft_ms == null ? null : r.ttft_ms / 1000
}

function median(values: number[]): number | null {
  if (values.length === 0) return null
  const s = [...values].sort((a, b) => a - b)
  const mid = s.length >> 1
  return s.length % 2 ? s[mid] : (s[mid - 1] + s[mid]) / 2
}
function mean(values: number[]): number | null {
  return values.length === 0 ? null : values.reduce((a, b) => a + b, 0) / values.length
}
const fmt = (v: number | null, digits: number, unit = '') => (v == null ? '—' : v.toFixed(digits) + unit)

interface Group {
  key: string
  endpoint: string
  model: string
  count: number
  errors: number
  aborted: number
  ttft: number[]
  tps: number[]
  tokens: number[]
}

function groupByModel(records: StatRecord[]): Group[] {
  const groups = new Map<string, Group>()
  for (const r of records) {
    const key = `${r.endpoint}\u0000${r.model}`
    let g = groups.get(key)
    if (!g) {
      g = { key, endpoint: r.endpoint, model: r.model, count: 0, errors: 0, aborted: 0, ttft: [], tps: [], tokens: [] }
      groups.set(key, g)
    }
    g.count++
    if (r.error) g.errors++
    if (r.aborted) g.aborted++
    const ttft = ttftSeconds(r)
    if (ttft != null) g.ttft.push(ttft)
    const tps = tokensPerSecond(r)
    if (tps != null) {
      g.tps.push(tps)
      g.tokens.push(r.completion_tokens!)
    }
  }
  // Fastest output first; models without a measurable speed go last.
  return [...groups.values()].sort((a, b) => (median(b.tps) ?? -1) - (median(a.tps) ?? -1))
}

export function Stats({ me, onOpen }: { me: User; onOpen: (id: string) => void }) {
  const [scope, setScope] = useState<Scope>('visible')
  const [range, setRange] = useState('all')
  const [endpoint, setEndpoint] = useState(ALL_ENDPOINTS)
  const [includeSuperseded, setIncludeSuperseded] = useState(true)
  const [data, setData] = useState<{ records: StatRecord[]; truncated: boolean } | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [convId, setConvId] = useState<string | null>(null)

  useEffect(() => {
    let stale = false
    setLoading(true)
    const days = RANGES.find((r) => r.value === range)?.days ?? 0
    const query = new URLSearchParams({ scope })
    if (days > 0) query.set('from', String(Date.now() - days * 86_400_000))
    api<{ records: StatRecord[]; truncated: boolean }>('GET', `/api/stats?${query}`)
      .then((d) => {
        if (stale) return
        setData(d)
        setError('')
      })
      .catch((e: Error) => !stale && setError(e.message))
      .finally(() => !stale && setLoading(false))
    return () => {
      stale = true
    }
  }, [scope, range])

  const endpoints = useMemo(() => [...new Set((data?.records ?? []).map((r) => r.endpoint))].sort(), [data])
  const records = useMemo(
    () =>
      (data?.records ?? []).filter(
        (r) => (endpoint === ALL_ENDPOINTS || r.endpoint === endpoint) && (includeSuperseded || !r.superseded),
      ),
    [data, endpoint, includeSuperseded],
  )
  const groups = useMemo(() => groupByModel(records), [records])
  const conversations = useMemo(() => {
    const seen = new Map<string, { id: string; title: string; owner: string; count: number }>()
    for (const r of records) {
      const c = seen.get(r.conversation_id)
      if (c) c.count++
      else seen.set(r.conversation_id, { id: r.conversation_id, title: r.title, owner: r.owner, count: 1 })
    }
    return [...seen.values()] // records arrive newest first, so this is most recently active first
  }, [records])
  const selectedConv = conversations.find((c) => c.id === convId) ?? conversations[0]

  // A model served by several endpoints needs the endpoint in its axis label to stay distinguishable.
  const ambiguous = new Set(groups.filter((g) => groups.some((o) => o !== g && o.model === g.model)).map((g) => g.key))
  const row = (g: Group) => ({
    key: g.key,
    label: (g.model || '（未知模型）') + (ambiguous.has(g.key) ? ` · ${g.endpoint}` : ''),
    model: g.model || '（未知模型）',
    endpoint: g.endpoint,
  })
  const speedRows = groups.filter((g) => g.tps.length > 0).map((g) => ({ ...row(g), value: median(g.tps)!, n: g.tps.length }))
  const ttftRows = groups
    .filter((g) => g.ttft.length > 0)
    .map((g) => ({ ...row(g), value: median(g.ttft)!, n: g.ttft.length }))
    .sort((a, b) => a.value - b.value)

  return (
    <div className="flex h-full min-h-0 flex-col">
      <PageHeader>
        <h1 className="font-medium">速度統計</h1>
        <div className="flex-1" />
        <Button variant="outline" size="sm" onClick={() => exportCsv(records)} disabled={records.length === 0}>
          <DownloadIcon /> 匯出 CSV
        </Button>
      </PageHeader>

      <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto p-4">
        <div className="flex flex-wrap items-center gap-3">
          <Select value={scope} onValueChange={(v) => setScope(v as Scope)}>
            <SelectTrigger aria-label="範圍" size="sm">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="visible">我的對話與別人共用的</SelectItem>
              <SelectItem value="mine">只有我的對話</SelectItem>
              {me.is_admin && <SelectItem value="all">全站（管理員）</SelectItem>}
            </SelectContent>
          </Select>
          <Select value={range} onValueChange={setRange}>
            <SelectTrigger aria-label="時間" size="sm">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {RANGES.map((r) => (
                <SelectItem key={r.value} value={r.value}>
                  {r.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Select value={endpoint} onValueChange={setEndpoint}>
            <SelectTrigger aria-label="端點" size="sm">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={ALL_ENDPOINTS}>全部端點</SelectItem>
              {endpoints.map((ep) => (
                <SelectItem key={ep} value={ep}>
                  {ep || '（未知）'}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <div className="flex items-center gap-2" title="同一題重新生成多次時，把每一次都算進統計">
            <Checkbox id="include-superseded" checked={includeSuperseded} onCheckedChange={(v) => setIncludeSuperseded(v === true)} />
            <Label htmlFor="include-superseded">包含被重新生成取代的回應</Label>
          </div>
          {loading && <Spinner />}
        </div>

        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}

        {!data ? null : records.length === 0 ? (
          <Empty>
            <EmptyHeader>
              <EmptyTitle>還沒有回應紀錄</EmptyTitle>
              <EmptyDescription>這個範圍內沒有任何模型回應。</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : (
          <div className={cn('flex flex-col gap-5 transition-opacity', loading && 'opacity-50')}>
            <p className="text-sm text-muted-foreground">
              共 {records.length} 筆回應紀錄，{groups.length} 個模型。
              {data.truncated && '（紀錄過多，只載入最新的 20,000 筆，請縮小時間範圍）'}
            </p>

            <div className="grid gap-4 lg:grid-cols-2">
              <RankedBars
                title="輸出速度（中位數）"
                description="tokens/s，越高越快。只計入端點有回報 token 數的回應。"
                rows={speedRows}
                digits={1}
                unit="tok/s"
              />
              <RankedBars title="首字延遲 TTFT（中位數）" description="秒，越低越快。" rows={ttftRows} digits={2} unit="s" />
            </div>

            <section className="flex flex-col gap-2">
              <h2 className="font-medium">依模型彙整</h2>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>模型</TableHead>
                    <TableHead>端點</TableHead>
                    <TableHead className="text-right">回應次數</TableHead>
                    <TableHead className="text-right">TTFT 中位數</TableHead>
                    <TableHead className="text-right">TTFT 平均</TableHead>
                    <TableHead className="text-right">tok/s 中位數</TableHead>
                    <TableHead className="text-right">tok/s 平均</TableHead>
                    <TableHead className="text-right">平均輸出 tokens</TableHead>
                    <TableHead className="text-right">錯誤</TableHead>
                    <TableHead className="text-right">中止</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {groups.map((g) => (
                    <TableRow key={g.key} className="tabular-nums">
                      <TableCell className="font-medium">{g.model || '（未知模型）'}</TableCell>
                      <TableCell>{g.endpoint || '（未知）'}</TableCell>
                      <TableCell className="text-right">{g.count}</TableCell>
                      <TableCell className="text-right">{fmt(median(g.ttft), 2, 's')}</TableCell>
                      <TableCell className="text-right">{fmt(mean(g.ttft), 2, 's')}</TableCell>
                      <TableCell className="text-right">{fmt(median(g.tps), 1)}</TableCell>
                      <TableCell className="text-right">{fmt(mean(g.tps), 1)}</TableCell>
                      <TableCell className="text-right">{fmt(mean(g.tokens), 0)}</TableCell>
                      <TableCell className="text-right">{g.errors}</TableCell>
                      <TableCell className="text-right">{g.aborted}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </section>

            {selectedConv && (
              <section className="flex flex-col gap-2">
                <h2 className="font-medium">依對話檢視</h2>
                <div className="flex flex-wrap items-center gap-3">
                  <Select value={selectedConv.id} onValueChange={setConvId}>
                    <SelectTrigger aria-label="對話" size="sm" className="max-w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {conversations.map((c) => (
                        <SelectItem key={c.id} value={String(c.id)}>
                          {c.title}（{c.owner}，{c.count} 筆）
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <ConvLink records={records} convId={selectedConv.id} me={me} onOpen={onOpen} />
                </div>
                <ConversationTable records={records.filter((r) => r.conversation_id === selectedConv.id)} />
              </section>
            )}
          </div>
        )}
      </div>
    </div>
  )
}

function ConvLink(props: { records: StatRecord[]; convId: string; me: User; onOpen: (id: string) => void }) {
  const rec = props.records.find((r) => r.conversation_id === props.convId)
  if (!rec) return null
  // Site-wide stats may list private conversations of other users, which cannot be opened.
  return rec.owner_id === props.me.id || rec.shared ? (
    <Button variant="outline" size="sm" onClick={() => props.onOpen(props.convId)}>
      <ExternalLinkIcon /> 開啟對話
    </Button>
  ) : (
    <span className="text-sm text-muted-foreground">這是 {rec.owner} 的私人對話，無法開啟內容</span>
  )
}

function ConversationTable({ records }: { records: StatRecord[] }) {
  const rows = [...records].sort((a, b) => a.turn - b.turn || a.id - b.id)
  // The fastest answer of each turn, when at least two can be compared.
  const fastest = new Map<number, number>()
  const comparable = new Map<number, number>()
  for (const r of rows) {
    const tps = tokensPerSecond(r)
    if (tps == null) continue
    comparable.set(r.turn, (comparable.get(r.turn) ?? 0) + 1)
    const best = rows.find((x) => x.id === fastest.get(r.turn))
    if (!best || tps > tokensPerSecond(best)!) fastest.set(r.turn, r.id)
  }
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead className="text-right">輪次</TableHead>
          <TableHead>模型</TableHead>
          <TableHead>端點</TableHead>
          <TableHead className="text-right">TTFT</TableHead>
          <TableHead className="text-right">tok/s</TableHead>
          <TableHead className="text-right">輸出 tokens</TableHead>
          <TableHead className="text-right">總耗時</TableHead>
          <TableHead>狀態</TableHead>
          <TableHead>時間</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((r, i) => {
          const tps = tokensPerSecond(r)
          const isFastest = fastest.get(r.turn) === r.id && (comparable.get(r.turn) ?? 0) > 1
          return (
            <TableRow key={r.id} className={cn('tabular-nums', i > 0 && rows[i - 1].turn !== r.turn && 'border-t-2')}>
              <TableCell className="text-right">{r.turn}</TableCell>
              <TableCell className="font-medium">{r.model}</TableCell>
              <TableCell>{r.endpoint}</TableCell>
              <TableCell className="text-right">{fmt(ttftSeconds(r), 2, 's')}</TableCell>
              <TableCell className="text-right">
                {isFastest && (
                  <Badge variant="secondary" className="mr-2">
                    本輪最快
                  </Badge>
                )}
                {fmt(tps, 1)}
              </TableCell>
              <TableCell className="text-right">{r.completion_tokens ?? '—'}</TableCell>
              <TableCell className="text-right">{r.total_ms == null ? '—' : (r.total_ms / 1000).toFixed(1) + 's'}</TableCell>
              <TableCell title={r.error}>
                {r.error ? '錯誤' : r.aborted ? '已中止' : '完成'}
                {r.superseded && '（已被取代）'}
              </TableCell>
              <TableCell>{new Date(r.created_at).toLocaleString()}</TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}

interface BarRow {
  key: string
  label: string
  model: string
  endpoint: string
  value: number
  n: number
}

const truncate = (s: string, max = 26) => (s.length > max ? s.slice(0, max - 1) + '…' : s)

/** Ranked horizontal bars: one series, one hue, value at the tip, details on hover. */
function RankedBars(props: { title: string; description: string; rows: BarRow[]; digits: number; unit: string }) {
  const rows = props.rows.slice(0, MAX_BARS)
  const config = { value: { label: props.unit, color: 'var(--chart-1)' } } satisfies ChartConfig
  return (
    <Card>
      <CardHeader>
        <CardTitle>{props.title}</CardTitle>
        <CardDescription>{props.description}</CardDescription>
      </CardHeader>
      <CardContent>
        {rows.length === 0 ? (
          <p className="text-sm text-muted-foreground">沒有可用的資料。</p>
        ) : (
          <ChartContainer config={config} className="aspect-auto w-full" style={{ height: rows.length * 40 + 12 }}>
            <BarChart accessibilityLayer data={rows} layout="vertical" barSize={16} margin={{ top: 0, bottom: 0, left: 0, right: 56 }}>
              <XAxis type="number" dataKey="value" hide />
              <YAxis
                type="category"
                dataKey="label"
                width={190}
                tickLine={false}
                tickMargin={8}
                tickFormatter={(v: string) => truncate(v)}
                className="text-xs"
              />
              <ChartTooltip
                cursor={{ fill: 'var(--muted)' }}
                content={({ active, payload }) => {
                  const r = active ? (payload?.[0]?.payload as BarRow | undefined) : undefined
                  return r ? (
                    <div className="grid gap-0.5 rounded-lg border bg-background px-2.5 py-1.5 text-xs shadow-xl">
                      <span className="text-sm font-medium tabular-nums">
                        {r.value.toFixed(props.digits)} {props.unit}
                      </span>
                      <span>{r.model}</span>
                      <span className="text-muted-foreground">
                        {r.endpoint} · {r.n} 筆回應
                      </span>
                    </div>
                  ) : null
                }}
              />
              <Bar dataKey="value" fill="var(--color-value)" radius={[0, 4, 4, 0]}>
                <LabelList
                  dataKey="value"
                  position="right"
                  offset={8}
                  className="fill-foreground"
                  fontSize={12}
                  formatter={(v: unknown) => (typeof v === 'number' ? v.toFixed(props.digits) : String(v))}
                />
              </Bar>
            </BarChart>
          </ChartContainer>
        )}
        {props.rows.length > MAX_BARS && <p className="mt-2 text-sm text-muted-foreground">只畫出前 {MAX_BARS} 個，其餘請見下方表格。</p>}
      </CardContent>
    </Card>
  )
}

function exportCsv(records: StatRecord[]) {
  const header = ['time', 'conversation_id', 'conversation', 'owner', 'turn', 'endpoint', 'model', 'ttft_ms', 'total_ms',
    'prompt_tokens', 'completion_tokens', 'tokens_per_second', 'status', 'superseded', 'error']
  const cell = (v: unknown) => {
    const s = v == null ? '' : String(v)
    return /[",\n\r]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s
  }
  const lines = records.map((r) =>
    [
      new Date(r.created_at).toISOString(), r.conversation_id, r.title, r.owner, r.turn, r.endpoint, r.model, r.ttft_ms, r.total_ms,
      r.prompt_tokens, r.completion_tokens, tokensPerSecond(r)?.toFixed(2), r.error ? 'error' : r.aborted ? 'aborted' : 'ok',
      r.superseded ? 1 : 0, r.error,
    ].map(cell).join(','),
  )
  // The BOM makes Excel read the file as UTF-8.
  const blob = new Blob(['﻿' + [header.join(','), ...lines].join('\r\n')], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `lm-ground-stats-${new Date().toISOString().slice(0, 10)}.csv`
  a.click()
  URL.revokeObjectURL(url)
  notify(`已匯出 ${records.length} 筆紀錄`)
}
