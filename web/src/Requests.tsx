import { EyeIcon, RefreshCwIcon } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'

import { PageHeader } from '@/components/page-header'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from '@/components/ui/empty'
import { Input } from '@/components/ui/input'
import { Spinner } from '@/components/ui/spinner'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { attempt, CodeView } from '@/lib/app'

import { api, type RequestLog } from './api'

interface Page {
  logs: RequestLog[]
  more: boolean
  retention_days: number
}

function statusText(l: RequestLog): string {
  const http = l.status === 0 ? '沒有回應' : `HTTP ${l.status}`
  return l.aborted ? `${http}（使用者中止）` : l.error ? `${http}（錯誤）` : http
}

function StatusBadge({ log }: { log: RequestLog }) {
  const failed = !log.aborted && (log.error !== '' || log.status === 0 || log.status >= 400)
  return <Badge variant={failed ? 'destructive' : log.aborted ? 'outline' : 'secondary'}>{statusText(log)}</Badge>
}

/** Admin-only list of every request sent to an LLM server, with the full request body and raw response. */
export function Requests({ openId, onSelect }: { openId: number | null; onSelect: (id: number | null) => void }) {
  const [logs, setLogs] = useState<RequestLog[] | null>(null)
  const [more, setMore] = useState(false)
  const [retention, setRetention] = useState(0)
  const [filter, setFilter] = useState('')
  const [loading, setLoading] = useState(false)

  const load = useCallback(async (before?: number) => {
    setLoading(true)
    const page = await attempt(() => api<Page>('GET', `/api/admin/requests${before ? `?before=${before}` : ''}`))
    setLoading(false)
    if (!page) return
    setLogs((prev) => (before && prev ? [...prev, ...page.logs] : page.logs))
    setMore(page.more)
    setRetention(page.retention_days)
  }, [])
  useEffect(() => {
    void load()
  }, [load])

  const needle = filter.trim().toLowerCase()
  const shown = (logs ?? []).filter(
    (l) => !needle || [l.username, l.endpoint, l.model, statusText(l)].some((s) => s.toLowerCase().includes(needle)),
  )

  return (
    <div className="flex h-full min-h-0 flex-col">
      <PageHeader>
        <h1 className="font-medium">請求紀錄</h1>
        <div className="flex-1" />
        <Input
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          placeholder="篩選：使用者、端點、模型或狀態"
          aria-label="篩選已載入的紀錄"
          className="h-8 w-64"
        />
        <Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
          <RefreshCwIcon /> 重新整理
        </Button>
      </PageHeader>
      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-4">
        <p className="text-sm text-muted-foreground">
          每一次送往 LLM server 的請求與原始回應，只有管理員看得到。
          {retention > 0 ? `紀錄保留 ${retention} 天後自動刪除。` : '紀錄不會自動刪除。'}
          圖片內容不會存入紀錄，只記錄圖片編號與大小。
        </p>
        {logs === null ? (
          <Spinner />
        ) : logs.length === 0 ? (
          <Empty>
            <EmptyHeader>
              <EmptyTitle>還沒有請求紀錄</EmptyTitle>
              <EmptyDescription>啟用這個功能之後送出的請求才會被記錄。</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>時間</TableHead>
                <TableHead>使用者</TableHead>
                <TableHead>端點</TableHead>
                <TableHead>模型</TableHead>
                <TableHead>狀態</TableHead>
                <TableHead className="text-right">耗時</TableHead>
                <TableHead className="text-right">內容</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {shown.map((l) => (
                <TableRow key={l.id}>
                  <TableCell>{new Date(l.created_at).toLocaleString()}</TableCell>
                  <TableCell>{l.username}</TableCell>
                  <TableCell>{l.endpoint}</TableCell>
                  <TableCell>{l.model}</TableCell>
                  <TableCell title={l.error}>
                    <StatusBadge log={l} />
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{(l.duration_ms / 1000).toFixed(1)}s</TableCell>
                  <TableCell className="text-right">
                    <Button variant="outline" size="sm" onClick={() => onSelect(l.id)}>
                      <EyeIcon /> 檢視
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
              {shown.length === 0 && (
                <TableRow>
                  <TableCell colSpan={7} className="text-muted-foreground">
                    沒有符合篩選條件的紀錄
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        )}
        {more && (
          <div>
            <Button variant="outline" onClick={() => logs && void load(logs[logs.length - 1].id)} disabled={loading}>
              載入更早的紀錄
            </Button>
          </div>
        )}
      </div>
      {openId != null && <RequestDetail id={openId} onClose={() => onSelect(null)} />}
    </div>
  )
}

function prettyJson(text: string): string {
  try {
    return JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    return text
  }
}

function RequestDetail({ id, onClose }: { id: number; onClose: () => void }) {
  const [log, setLog] = useState<RequestLog | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    let stale = false
    setLog(null)
    setError('')
    api<RequestLog>('GET', `/api/admin/requests/${id}`)
      .then((l) => !stale && setLog(l))
      .catch((e: Error) => !stale && setError(e.message))
    return () => {
      stale = true
    }
  }, [id])

  const headers = Object.entries(log?.response_headers ?? {})
    .map(([name, values]) => `${name}: ${values.join(', ')}`)
    .join('\n')
  const facts: [string, string][] = log
    ? [
        ['時間', new Date(log.created_at).toLocaleString()],
        ['使用者', log.username],
        ['請求', `POST ${log.url}`],
        ['模型', log.model],
        ['狀態', `${statusText(log)}，耗時 ${(log.duration_ms / 1000).toFixed(2)}s`],
        ['對話編號', String(log.conversation_id)],
      ]
    : []

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>請求紀錄 #{id}</DialogTitle>
          <DialogDescription>送往 LLM server 的請求內容，以及 server 回傳的原始回應。</DialogDescription>
        </DialogHeader>
        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        {!log && !error && <Spinner />}
        {log && (
          <div className="flex min-w-0 flex-col gap-3">
            <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
              {facts.map(([name, value]) => (
                <div key={name} className="contents">
                  <dt className="text-muted-foreground">{name}</dt>
                  <dd className="break-all">{value}</dd>
                </div>
              ))}
            </dl>
            {log.error && (
              <Alert variant="destructive">
                <AlertDescription className="break-words whitespace-pre-wrap">{log.error}</AlertDescription>
              </Alert>
            )}
            <CodeView title="Request body" language="json" value={prettyJson(log.request_body ?? '')} />
            <CodeView title="Response headers" value={headers || '（沒有收到回應）'} />
            {log.truncated && <p className="text-sm text-muted-foreground">回應超過 2 MB，只保留了前 2 MB。</p>}
            <CodeView title="Response body（server 回傳的原始內容）" value={log.response_body || '（空白）'} className="max-h-[32rem]" />
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
