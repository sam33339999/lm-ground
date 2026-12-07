import { BookmarkIcon, MessageSquarePlusIcon, PlusIcon, SearchIcon, Trash2Icon, UsersIcon } from 'lucide-react'
import { useCallback, useEffect, useState, type FormEvent } from 'react'

import { PageHeader } from '@/components/page-header'
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from '@/components/ui/accordion'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { attempt, CopyButton, IconButton, notify, Response, useConfirm } from '@/lib/app'
import { metrics } from '@/lib/export'
import { cn } from '@/lib/utils'

import { api, type Message, type Prompt, type User } from './api'

const BLANK: Prompt = { id: 0, owner_id: 0, owner: '', title: '', content: '', note: '', shared: false, created_at: 0, updated_at: 0, output_count: 0, outputs: [] }

/**
 * The prompt library: prompts worth keeping, each with the answers different models gave.
 * Prompts get here from the bookmark button on a message in a conversation, or are typed in.
 */
export function Prompts(props: { me: User; openId: number | null; onSelect: (id: number | null) => void; onUse: (content: string) => void }) {
  const { me, openId } = props
  const confirm = useConfirm()
  const [list, setList] = useState<Prompt[] | null>(null)
  const [query, setQuery] = useState('')
  const [current, setCurrent] = useState<Prompt | null>(null)
  const [creating, setCreating] = useState(false)

  const reload = useCallback(async () => {
    const prompts = await attempt(() => api<Prompt[]>('GET', '/api/prompts'))
    if (prompts) setList(prompts)
  }, [])
  useEffect(() => void reload(), [reload])

  useEffect(() => {
    setCurrent(null)
    if (openId == null) return
    let stale = false
    void attempt(() => api<{ prompt: Prompt }>('GET', `/api/prompts/${openId}`)).then((res) => {
      if (stale) return
      if (res) {
        setCreating(false)
        setCurrent(res.prompt)
      } else props.onSelect(null)
    })
    return () => {
      stale = true
    }
  }, [openId]) // eslint-disable-line react-hooks/exhaustive-deps -- reload only when another prompt is opened

  async function save(draft: Prompt) {
    const body = { title: draft.title, content: draft.content, note: draft.note, shared: draft.shared }
    const res = await attempt(() =>
      draft.id ? api<{ prompt: Prompt }>('PUT', `/api/prompts/${draft.id}`, body) : api<{ prompt: Prompt; merged: boolean }>('POST', '/api/prompts', body),
    )
    if (!res) return
    notify('merged' in res && res.merged ? '提示詞庫裡已有相同內容，已開啟它' : '已儲存')
    setCreating(false)
    setCurrent(res.prompt)
    void reload()
    if (res.prompt.id !== openId) props.onSelect(res.prompt.id)
  }

  async function remove(p: Prompt) {
    const ok = await confirm({
      title: `刪除提示詞「${p.title}」？`,
      description: p.output_count > 0 ? `已儲存的 ${p.output_count} 個模型回應會一併刪除。` : undefined,
      action: '刪除',
      destructive: true,
    })
    if (ok && (await attempt(() => api('DELETE', `/api/prompts/${p.id}`)))) {
      props.onSelect(null)
      void reload()
    }
  }

  async function removeOutput(p: Prompt, outputId: number) {
    const res = await attempt(() => api<{ prompt: Prompt }>('DELETE', `/api/prompts/${p.id}/outputs/${outputId}`))
    if (res) {
      setCurrent(res.prompt)
      void reload()
    }
  }

  const q = query.trim().toLowerCase()
  const shown = (list ?? []).filter((p) => !q || p.title.toLowerCase().includes(q) || p.content.toLowerCase().includes(q))
  const editing = creating ? BLANK : current

  return (
    <div className="flex h-full min-h-0 flex-col">
      <PageHeader>
        <h1 className="font-medium">提示詞庫</h1>
        <Button
          size="sm"
          className="ml-auto"
          onClick={() => {
            props.onSelect(null)
            setCreating(true)
          }}
        >
          <PlusIcon /> 新增提示詞
        </Button>
      </PageHeader>
      <div className="flex min-h-0 flex-1 max-md:flex-col">
        <div className="flex w-80 shrink-0 flex-col gap-2 border-r p-3 max-md:max-h-64 max-md:w-full max-md:border-r-0 max-md:border-b">
          <InputGroup>
            <InputGroupAddon>
              <SearchIcon />
            </InputGroupAddon>
            <InputGroupInput type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜尋標題或內容" aria-label="搜尋提示詞" />
          </InputGroup>
          <div className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto">
            {list != null && shown.length === 0 && <p className="px-2 py-1 text-sm text-muted-foreground">{q ? '沒有符合的提示詞' : '還沒有提示詞'}</p>}
            {shown.map((p) => (
              <a
                key={p.id}
                href={`#/prompts/${p.id}`}
                className={cn('flex flex-col gap-0.5 rounded-md px-2 py-1.5 text-sm hover:bg-muted', p.id === openId && !creating && 'bg-muted')}
              >
                <span className="flex items-center gap-1.5">
                  <span className="min-w-0 flex-1 truncate font-medium">{p.title}</span>
                  {p.owner_id !== me.id ? (
                    <span className="shrink-0 text-xs text-muted-foreground">{p.owner}</span>
                  ) : (
                    p.shared && <UsersIcon className="size-3.5 shrink-0 text-muted-foreground" aria-label="已共用" />
                  )}
                </span>
                <span className="truncate text-xs text-muted-foreground">
                  {p.output_count > 0 ? `${p.output_count} 個回應 · ` : ''}
                  {p.content}
                </span>
              </a>
            ))}
          </div>
        </div>
        <div className="min-h-0 min-w-0 flex-1 overflow-y-auto p-4">
          {editing ? (
            <PromptEditor
              key={editing.id}
              prompt={editing}
              editable={!editing.id || editing.owner_id === me.id || me.is_admin}
              onSave={(draft) => void save(draft)}
              onDelete={() => void remove(editing)}
              onDeleteOutput={(oid) => void removeOutput(editing, oid)}
              onUse={props.onUse}
            />
          ) : (
            <Empty className="h-full">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <BookmarkIcon />
                </EmptyMedia>
                <EmptyTitle>收藏值得留下的提示詞</EmptyTitle>
                <EmptyDescription>在對話中把滑鼠移到你的訊息上，按書籤按鈕就能連同各模型的回應一起存進來；同一段提示詞再存一次，新的回應會累積在同一筆裡。</EmptyDescription>
              </EmptyHeader>
              <EmptyContent>{list != null && list.length > 0 && <p className="text-sm text-muted-foreground">從左側選一個提示詞。</p>}</EmptyContent>
            </Empty>
          )}
        </div>
      </div>
    </div>
  )
}

function PromptEditor(props: {
  prompt: Prompt
  editable: boolean
  onSave: (draft: Prompt) => void
  onDelete: () => void
  onDeleteOutput: (outputId: number) => void
  onUse: (content: string) => void
}) {
  const { prompt, editable } = props
  const [draft, setDraft] = useState(prompt)
  const isNew = !prompt.id
  const dirty = draft.title !== prompt.title || draft.content !== prompt.content || draft.note !== prompt.note || draft.shared !== prompt.shared
  const outputs = prompt.outputs ?? []

  function submit(e: FormEvent) {
    e.preventDefault()
    props.onSave(draft)
  }

  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-6">
      <form onSubmit={submit}>
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="prompt-title">標題</FieldLabel>
            <Input
              id="prompt-title"
              value={draft.title}
              disabled={!editable}
              onChange={(e) => setDraft({ ...draft, title: e.target.value })}
              placeholder="留空會用內容的開頭"
              maxLength={100}
            />
          </Field>
          <Field>
            <div className="flex items-center justify-between">
              <FieldLabel htmlFor="prompt-content">提示詞</FieldLabel>
              {draft.content && <CopyButton value={draft.content} label="複製提示詞" size="icon-xs" />}
            </div>
            <Textarea
              id="prompt-content"
              rows={6}
              value={draft.content}
              disabled={!editable}
              onChange={(e) => setDraft({ ...draft, content: e.target.value })}
              className="max-h-96 font-mono text-sm"
              required
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="prompt-note">備註</FieldLabel>
            <Textarea
              id="prompt-note"
              rows={2}
              value={draft.note}
              disabled={!editable}
              onChange={(e) => setDraft({ ...draft, note: e.target.value })}
              placeholder="為什麼有趣、適合測什麼、哪個模型表現好…"
            />
          </Field>
          <Field orientation="horizontal">
            <Switch id="prompt-shared" checked={draft.shared} disabled={!editable} onCheckedChange={(shared) => setDraft({ ...draft, shared })} />
            <FieldContent>
              <FieldLabel htmlFor="prompt-shared">共用給所有使用者</FieldLabel>
              <FieldDescription>其他人可以看到這個提示詞和它的回應，但不能修改。</FieldDescription>
            </FieldContent>
          </Field>
          <Field orientation="horizontal" className="justify-end">
            {!isNew && editable && (
              <Button type="button" variant="outline" className="mr-auto" onClick={props.onDelete}>
                <Trash2Icon /> 刪除
              </Button>
            )}
            {!isNew && (
              <Button type="button" variant="outline" onClick={() => props.onUse(draft.content)}>
                <MessageSquarePlusIcon /> 用於新對話
              </Button>
            )}
            {editable && (
              <Button type="submit" disabled={!isNew && !dirty}>
                {isNew ? '新增' : '儲存變更'}
              </Button>
            )}
          </Field>
        </FieldGroup>
      </form>

      {!isNew && (
        <section className="flex flex-col gap-2">
          <h2 className="font-medium">各模型的回應（{outputs.length}）</h2>
          {outputs.length === 0 ? (
            <p className="text-sm text-muted-foreground">還沒有回應。在對話裡送出這段提示詞，再按訊息上的書籤按鈕，回應就會存到這裡。</p>
          ) : (
            <Accordion type="multiple" defaultValue={outputs.length === 1 ? [String(outputs[0].id)] : []}>
              {outputs.map((o) => {
                const speed = metrics({ meta: o.meta } as Message)
                return (
                  <AccordionItem key={o.id} value={String(o.id)}>
                    <AccordionTrigger>
                      <span className="flex min-w-0 flex-wrap items-center gap-2">
                        <span className="font-medium">{o.model}</span>
                        {o.endpoint && <Badge variant="outline">{o.endpoint}</Badge>}
                        <span className="text-xs font-normal text-muted-foreground">
                          {new Date(o.created_at).toLocaleString()}
                          {speed && ` · ${speed}`}
                        </span>
                      </span>
                    </AccordionTrigger>
                    <AccordionContent className="flex flex-col gap-2">
                      <div className="flex justify-end">
                        <CopyButton value={o.content} label="複製回應（Markdown）" size="icon-xs" />
                        {editable && (
                          <IconButton label="刪除這個回應" size="icon-xs" onClick={() => props.onDeleteOutput(o.id)}>
                            <Trash2Icon />
                          </IconButton>
                        )}
                      </div>
                      <Response text={o.content} />
                    </AccordionContent>
                  </AccordionItem>
                )
              })}
            </Accordion>
          )}
        </section>
      )}
    </div>
  )
}
