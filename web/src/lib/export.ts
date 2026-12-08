import type { ConvDetail, Message } from '@/api'

/** "TTFT 0.32s · 45.2 tok/s · 512 tokens · 11.3s" */
export function metrics(m: Message): string {
  const x = m.meta
  const parts: string[] = []
  if (x.ttft_ms != null) parts.push(`TTFT ${(x.ttft_ms / 1000).toFixed(2)}s`)
  const tokens = x.usage?.completion_tokens
  if (tokens != null && x.total_ms != null) {
    const genSeconds = (x.total_ms - (x.ttft_ms ?? 0) - (x.tool_ms ?? 0)) / 1000
    if (genSeconds > 0) parts.push(`${(tokens / genSeconds).toFixed(1)} tok/s`)
    parts.push(`${tokens} tokens`)
  } else if (x.chunks) {
    parts.push(`${x.chunks} chunks（端點未回報 token 數）`)
  }
  if (x.tool_ms) parts.push(`工具 ${(x.tool_ms / 1000).toFixed(1)}s`)
  if (x.total_ms != null) parts.push(`${(x.total_ms / 1000).toFixed(1)}s`)
  if (x.reasoning_effort) parts.push(`思考強度 ${x.reasoning_effort}`)
  if (x.thinking) parts.push(x.thinking === 'on' ? '思考開' : '思考關')
  if (x.finish_reason && x.finish_reason !== 'stop') parts.push(`結束原因：${x.finish_reason}`)
  if (x.aborted) parts.push('已中止')
  return parts.join(' · ')
}

const quote = (text: string) =>
  text
    .split('\n')
    .map((line) => `> ${line}`)
    .join('\n')

/**
 * The conversation as one Markdown document: each turn's question followed by every model's current
 * answer with its speed, so the comparison reads top to bottom. Regenerated (superseded) answers are left out.
 */
export function conversationMarkdown(d: ConvDetail): string {
  const { conversation: c, targets, messages } = d
  const out: string[] = [`# ${c.title}`, '']
  out.push(`- 擁有者：${c.owner}`, `- 模型：${targets.map((t) => `${t.model}（${t.endpoint_name || '端點已刪除'}）`).join('、') || '無'}`)
  out.push(`- 匯出時間：${new Date().toLocaleString()}`, '')
  if (c.system_prompt.trim()) out.push('## System prompt', '', quote(c.system_prompt), '')

  for (const um of messages.filter((m) => m.role === 'user')) {
    out.push(`## 第 ${um.turn} 輪`, '', '**使用者**', '')
    if (um.content) out.push(um.content, '')
    for (const id of um.images) out.push(`![圖片](${location.origin}/api/images/${id})`, '')
    for (const t of targets) {
      const answer = messages.find((m) => m.target_id === t.id && m.turn === um.turn && !m.superseded && !m.live)
      if (!answer) continue
      out.push(`### ${t.model}`, '')
      const speed = metrics(answer)
      if (speed) out.push(`*${speed}*`, '')
      for (const call of answer.meta.tool_calls ?? []) {
        out.push(`搜尋「${call.query}」${call.error ? `：失敗（${call.error}）` : ''}`, '')
        for (const r of call.results ?? []) out.push(`- [${r.title || r.url}](${r.url})`)
        if (call.results?.length) out.push('')
      }
      if (answer.reasoning) out.push('<details><summary>思考過程</summary>', '', answer.reasoning, '', '</details>', '')
      if (answer.content) out.push(answer.content, '')
      if (answer.meta.error) out.push(`> 錯誤：${answer.meta.error}`, '')
    }
  }
  return out.join('\n').trimEnd() + '\n'
}

export function downloadText(filename: string, text: string, mime: string) {
  const url = URL.createObjectURL(new Blob([text], { type: mime }))
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  a.click()
  URL.revokeObjectURL(url)
}

/** A title made safe to use as a file name. */
export const fileName = (title: string) => title.replace(/[\\/:*?"<>|\n\r\t]+/g, ' ').trim().slice(0, 80) || 'conversation'
