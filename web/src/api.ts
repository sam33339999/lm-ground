export interface User {
  id: number
  username: string
  is_admin: boolean
}

export interface Bootstrap {
  user: User | null
  allow_signup: boolean
  has_users: boolean
  /** The server records every LLM request for admins (LMG_REQUEST_LOG). */
  request_log: boolean
  /** Site-wide defaults (admin-set over built-in); every field is set. */
  site_prefs: Required<{ [K in keyof Prefs]: NonNullable<Prefs[K]> }>
  /** The signed-in user's own overrides; a missing/null field follows the site default. */
  prefs: Prefs
}

/** Display preferences, layered: built-in default < site default < personal override. */
export interface Prefs {
  /** Root font size in px. */
  font_size?: number | null
}

export interface Endpoint {
  id: number
  owner_id: number
  owner: string
  name: string
  base_url: string
  has_key: boolean
  /** The stored key with its middle masked; the key itself never leaves the server. */
  key_hint: string
  shared: boolean
  /** How this server takes a reasoning effort: flat `reasoning_effort`, or a `reasoning` object with `effort`. */
  effort_format: EffortFormat
}

export type EffortFormat = 'reasoning_effort' | 'reasoning'

/** A reusable persona: a named system prompt a conversation can start from. */
export interface Soul {
  id: number
  owner_id: number
  owner: string
  name: string
  prompt: string
  shared: boolean
}

/** A tool the server can run for a model. `kind` is what it does; `provider` is which service does it. */
export interface Tool {
  id: number
  owner_id: number
  owner: string
  name: string
  kind: 'web_search'
  provider: 'deepseek' | 'searxng'
  base_url: string
  has_key: boolean
  key_hint: string
  /** Results returned per search. */
  count: number
  shared: boolean
}

/** A saved prompt and, on the detail call, the answers different models gave to it. */
export interface Prompt {
  id: number
  owner_id: number
  owner: string
  title: string
  content: string
  note: string
  shared: boolean
  created_at: number
  updated_at: number
  output_count: number
  outputs?: PromptOutput[]
}

export interface PromptOutput {
  id: number
  model: string
  endpoint: string
  content: string
  reasoning: string
  meta: Meta
  created_at: number
}

export interface SearchResult {
  title: string
  url: string
  snippet: string
  site?: string
  date?: string
}

/** One tool invocation made while producing an answer. */
export interface ToolCall {
  id: string
  name: string
  query: string
  status: 'running' | 'done' | 'error'
  results?: SearchResult[]
  error?: string
  ms?: number
}

/** One stretch of producing an answer: the model thinking, the model writing, or a tool running. */
export interface Phase {
  kind: 'reasoning' | 'content' | 'tool'
  /** Which entry of tool_calls, for a tool phase. */
  tool_id?: string
  /** Milliseconds after the answer was started. */
  at: number
  /** How long it took; 0 while running. */
  ms: number
  running?: boolean
}

export interface ConvSummary {
  /** Public ULID. */
  id: string
  owner_id: number
  owner: string
  title: string
  shared: boolean
  updated_at: number
  /** The server is generating an answer in this conversation right now. */
  running: boolean
  /** Pinned / archived by the signed-in user; personal, even for shared conversations. */
  pinned: boolean
  archived: boolean
  /** Produced by a run of a schedule. */
  scheduled?: boolean
}

export interface Params {
  temperature?: number | null
  top_p?: number | null
  max_tokens?: number | null
}

export interface Conversation {
  /** Public ULID. */
  id: string
  owner_id: number
  owner: string
  title: string
  system_prompt: string
  params: Params
  shared: boolean
  updated_at: number
  /** Ids of the tools the models may call in this conversation. */
  tool_ids: number[]
}

/** One column of a conversation: an endpoint + model that answers every turn. */
export interface Target {
  id: number
  endpoint_id: number | null
  endpoint_name: string
  model: string
  usable: boolean
  /** Sent in the endpoint's effort format; '' leaves it to the server. The accepted values depend on the server and model. */
  reasoning_effort: string
  /** Sent as chat_template_kwargs (llama.cpp, vLLM); '' leaves it to the server. */
  thinking: '' | 'on' | 'off'
}

export type ThinkingOptions = Pick<Target, 'reasoning_effort' | 'thinking'>

export interface Meta {
  endpoint?: string
  model?: string
  /** The thinking options the answer was asked for with, when any were set. */
  reasoning_effort?: string
  thinking?: 'on' | 'off'
  total_ms?: number
  ttft_ms?: number
  chunks?: number
  status?: number
  usage?: { prompt_tokens?: number; completion_tokens?: number; total_tokens?: number }
  finish_reason?: string
  aborted?: boolean
  error?: string
  /** Id of the admin request-log entry, present when request logging is on. */
  log_id?: number
  tool_calls?: ToolCall[]
  /** Time spent running tools; not generation time. */
  tool_ms?: number
  /** What happened while answering, in order. Absent on answers made before this was recorded. */
  timeline?: Phase[]
}

export interface Message {
  id: number
  target_id: number | null
  turn: number
  role: 'user' | 'assistant'
  content: string
  reasoning: string
  images: string[]
  meta: Meta
  created_at: number
  /** An older answer that was regenerated; kept as history. */
  superseded?: boolean
  /** Client-only: this answer is still streaming. */
  live?: boolean
}

export interface ConvDetail {
  conversation: Conversation
  targets: Target[]
  messages: Message[]
  /** Answers the server is still generating; attach to them to follow along. */
  running: { target_id: number; turn: number }[]
}

/** One model a schedule asks. Like a conversation's target, but not yet a column of anything. */
export interface ScheduleTarget extends ThinkingOptions {
  endpoint_id: number
  endpoint_name: string
  model: string
  /** False if the endpoint is gone or no longer shared with the owner; a run skips it. */
  usable: boolean
}

/** A fixed prompt sent to chosen models at the times a cron expression gives. Each run is a new conversation. */
export interface Schedule {
  id: number
  owner_id: number
  name: string
  /** Standard 5-field cron expression, read in `timezone`. */
  cron: string
  /** IANA time zone name, e.g. Asia/Taipei. */
  timezone: string
  prompt: string
  system_prompt: string
  targets: ScheduleTarget[]
  /** The only tools a run may use. */
  tool_ids: number[]
  enabled: boolean
  /** Null while disabled. */
  next_run_at: number | null
  last_run_at: number | null
  /** What went wrong in the last run; empty if it went well. */
  last_error: string
  running: boolean
  updated_at: number
}

/** One run of a schedule: the conversation it produced and how it went. */
export interface ScheduleRun {
  /** The conversation's public id. */
  id: string
  title: string
  created_at: number
  running: boolean
  answers: number
  errors: number
}

export interface ScheduleDetail {
  schedule: Schedule
  runs: ScheduleRun[]
}

/** A checked cron expression and the next times it would run. */
export interface CronPreview {
  cron: string
  next_runs: number[]
}

/** One generation (answer) with its timing, as returned by /api/stats. */
export interface StatRecord {
  id: number
  conversation_id: string
  title: string
  owner_id: number
  owner: string
  shared: boolean
  turn: number
  superseded: boolean
  created_at: number
  endpoint: string
  model: string
  ttft_ms: number | null
  total_ms: number | null
  tool_ms: number
  prompt_tokens: number | null
  completion_tokens: number | null
  error: string
  aborted: boolean
}

/** One request sent to an LLM server, from the admin request log. Bodies are only present on the detail call. */
export interface RequestLog {
  id: number
  created_at: number
  user_id: number
  username: string
  conversation_id: string
  endpoint: string
  url: string
  model: string
  status: number
  duration_ms: number
  truncated: boolean
  error: string
  aborted: boolean
  request_body?: string
  response_headers?: Record<string, string[]>
  response_body?: string
}

export type StreamEvent =
  /** Everything produced before this client started watching. Always the first event. */
  | { type: 'snapshot'; content: string; reasoning: string; tools: ToolCall[]; timeline: Phase[] }
  | { type: 'content' | 'reasoning'; text: string }
  | { type: 'tool'; call: ToolCall }
  | { type: 'timeline'; timeline: Phase[] }
  /** Attach only: the answer is not being generated any more; reload the conversation to get it. */
  | { type: 'gone' }
  | { type: 'done'; message: Message }
  | { type: 'error'; error: string }

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

async function handle<T>(res: Response): Promise<T> {
  let data: unknown = null
  try {
    data = await res.json()
  } catch {
    // non-JSON body; fall through with null
  }
  if (!res.ok) {
    if (res.status === 401) window.dispatchEvent(new Event('lmg:unauthorized'))
    const msg = (data as { error?: string } | null)?.error ?? `HTTP ${res.status}`
    throw new ApiError(res.status, msg)
  }
  return data as T
}

export async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  return handle<T>(res)
}

export async function uploadImage(file: Blob): Promise<string> {
  const res = await fetch('/api/images', {
    method: 'POST',
    headers: { 'Content-Type': file.type || 'application/octet-stream' },
    body: file,
  })
  return (await handle<{ id: string }>(res)).id
}

/**
 * Watches one target's answer for one turn; resolves when the stream ends. With attach=false it first
 * starts the generation. The answer is produced by the server either way: aborting the signal, or
 * losing the connection, only stops watching.
 */
export async function streamGenerate(
  convId: string,
  targetId: number,
  turn: number,
  attach: boolean,
  signal: AbortSignal,
  onEvent: (ev: StreamEvent) => void,
): Promise<void> {
  const url = `/api/conversations/${convId}/generate`
  const res = attach
    ? await fetch(`${url}?target_id=${targetId}&turn=${turn}`, { signal })
    : await fetch(url, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ target_id: targetId, turn }),
        signal,
      })
  if (!res.ok || !res.body) {
    await handle(res)
    throw new ApiError(res.status, '伺服器沒有回傳串流')
  }
  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buf = ''
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    buf += decoder.decode(value, { stream: true })
    let i: number
    while ((i = buf.indexOf('\n\n')) >= 0) {
      const block = buf.slice(0, i)
      buf = buf.slice(i + 2)
      for (const line of block.split('\n')) {
        if (!line.startsWith('data:')) continue
        let ev: StreamEvent
        try {
          ev = JSON.parse(line.slice(5)) as StreamEvent
        } catch {
          continue
        }
        onEvent(ev)
      }
    }
  }
}
