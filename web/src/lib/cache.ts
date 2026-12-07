import type { ConvDetail, ConvSummary } from '@/api'

/**
 * Browser-side cache of conversations, so one opens instantly (and is readable offline) while the
 * server copy is fetched. The server stays the source of truth: every open re-syncs.
 * Entries are per user and dropped on logout; only the most recently used conversations are kept.
 */
const PREFIX = 'lmg:cache:'
const INDEX = `${PREFIX}index`
const MAX_CONVERSATIONS = 30

const read = <T>(key: string): T | null => {
  try {
    const raw = localStorage.getItem(key)
    return raw ? (JSON.parse(raw) as T) : null
  } catch {
    return null
  }
}

function write(key: string, value: unknown): boolean {
  try {
    localStorage.setItem(key, JSON.stringify(value))
    return true
  } catch {
    return false // storage full or unavailable; the cache is optional
  }
}

const convKey = (userId: number, convId: string) => `${PREFIX}${userId}:c:${convId}`

/** Marks a key as most recently used and evicts the oldest entries beyond the limit. */
function touch(key: string, keep = MAX_CONVERSATIONS) {
  const index = (read<string[]>(INDEX) ?? []).filter((k) => k !== key)
  index.push(key)
  while (index.length > keep) localStorage.removeItem(index.shift()!)
  write(INDEX, index)
}

export const cache = {
  getConversation: (userId: number, convId: string) => read<ConvDetail>(convKey(userId, convId)),

  setConversation(userId: number, detail: ConvDetail) {
    const key = convKey(userId, detail.conversation.id)
    // Answers still streaming are not cached; the server reports them as running on the next sync.
    const value: ConvDetail = { ...detail, messages: detail.messages.filter((m) => !m.live), running: [] }
    if (!write(key, value)) {
      touch(key, Math.floor(MAX_CONVERSATIONS / 3)) // out of space: drop most of the older entries and retry once
      if (!write(key, value)) return
    }
    touch(key)
  },

  removeConversation: (userId: number, convId: string) => localStorage.removeItem(convKey(userId, convId)),

  getList: (userId: number) => read<ConvSummary[]>(`${PREFIX}${userId}:list`),
  setList: (userId: number, list: ConvSummary[]) => void write(`${PREFIX}${userId}:list`, list),

  /** Removes everything cached, for every user of this browser. */
  clear() {
    for (const key of Object.keys(localStorage)) if (key.startsWith(PREFIX)) localStorage.removeItem(key)
  },
}
