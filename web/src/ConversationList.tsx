import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  CalendarClockIcon,
  ChevronRightIcon,
  ClipboardCopyIcon,
  CopyPlusIcon,
  DownloadIcon,
  ExternalLinkIcon,
  LinkIcon,
  MessageSquareIcon,
  PencilIcon,
  PinIcon,
  PinOffIcon,
  SearchIcon,
  SparklesIcon,
  Trash2Icon,
  UsersIcon,
} from 'lucide-react'
import { useState, type FormEvent } from 'react'

import { Button } from '@/components/ui/button'
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuSub,
  ContextMenuSubContent,
  ContextMenuSubTrigger,
  ContextMenuTrigger,
} from '@/components/ui/context-menu'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'
import {
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from '@/components/ui/sidebar'
import { Spinner } from '@/components/ui/spinner'
import { attempt, copyText, notify, useConfirm } from '@/lib/app'
import { cache } from '@/lib/cache'
import { conversationMarkdown, downloadText, fileName } from '@/lib/export'
import { cn } from '@/lib/utils'

import { api, type ConvDetail, type ConvSummary, type User } from './api'

const convUrl = (id: string) => `${location.origin}${location.pathname}#/c/${id}`

/**
 * The sidebar's conversations: search, pinned / own / shared-by-others / archived groups, and a
 * right-click menu on each. Items are real links, so middle-click and Ctrl-click open a new tab.
 */
export function ConversationList(props: {
  me: User
  convs: ConvSummary[]
  currentId: string | null
  onOpen: (id: string | null) => void
  /** The list needs reloading. */
  onChanged: () => void
  /** The given conversation was changed from here; an open view of it should reload. */
  onTouched: (id: string) => void
}) {
  const { me, convs, currentId } = props
  const confirm = useConfirm()
  const [query, setQuery] = useState('')
  const [showArchived, setShowArchived] = useState(false)
  const [showScheduled, setShowScheduled] = useState(false)
  const [renaming, setRenaming] = useState<ConvSummary | null>(null)
  const [busyId, setBusyId] = useState<string | null>(null)

  const changed = (c: ConvSummary) => {
    props.onChanged()
    props.onTouched(c.id)
  }
  const detail = (c: ConvSummary) => attempt(() => api<ConvDetail>('GET', `/api/conversations/${c.id}`))

  async function mark(c: ConvSummary, body: { pinned?: boolean; archived?: boolean }) {
    if (await attempt(() => api('PUT', `/api/conversations/${c.id}/mark`, body))) props.onChanged()
  }
  async function patch(c: ConvSummary, body: { title?: string; shared?: boolean }) {
    if (await attempt(() => api('PATCH', `/api/conversations/${c.id}`, body))) changed(c)
  }
  async function autoTitle(c: ConvSummary) {
    setBusyId(c.id)
    const res = await attempt(() => api<{ title: string }>('POST', `/api/conversations/${c.id}/title`))
    setBusyId(null)
    if (res) changed(c)
  }
  async function fork(c: ConvSummary) {
    const d = await attempt(() => api<ConvDetail>('POST', `/api/conversations/${c.id}/fork`))
    if (d) {
      props.onChanged()
      props.onOpen(d.conversation.id)
    }
  }
  async function remove(c: ConvSummary) {
    if (!(await confirm({ title: `刪除對話「${c.title}」？`, description: '刪除後無法復原。', action: '刪除', destructive: true }))) return
    if (await attempt(() => api('DELETE', `/api/conversations/${c.id}`))) {
      cache.removeConversation(me.id, c.id)
      if (c.id === currentId) props.onOpen(null)
      props.onChanged()
    }
  }
  async function exportAs(c: ConvSummary, format: 'md' | 'json') {
    const d = await detail(c)
    if (!d) return
    if (format === 'md') downloadText(`${fileName(c.title)}.md`, conversationMarkdown(d), 'text/markdown')
    else downloadText(`${fileName(c.title)}.json`, JSON.stringify({ ...d, running: undefined }, null, 2), 'application/json')
  }
  async function copyMarkdown(c: ConvSummary) {
    const d = await detail(c)
    if (!d) return
    await copyText(conversationMarkdown(d))
    notify('已複製對話內容')
  }

  const item = (c: ConvSummary) => {
    const mine = c.owner_id === me.id
    return (
      <ContextMenu key={c.id}>
        <ContextMenuTrigger asChild>
          <SidebarMenuItem>
            <SidebarMenuButton asChild isActive={c.id === currentId} title={c.title}>
              <a href={`#/c/${c.id}`}>
                {c.scheduled ? <CalendarClockIcon aria-label="排程產生" /> : <MessageSquareIcon />}
                <span className="min-w-0 flex-1 truncate">{c.title}</span>
                {/* In the row, not laid over it: a long owner name must shorten the title, not cover it. */}
                {(c.running || busyId === c.id || c.pinned || c.shared || !mine) && (
                  <span className="flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
                    {(c.running || busyId === c.id) && <Spinner className="size-3.5" aria-label={c.running ? '生成中' : '命名中'} />}
                    {c.pinned && <PinIcon className="size-3.5" aria-label="已固定" />}
                    {!mine ? (
                      <span className="max-w-20 truncate" title={c.owner}>
                        {c.owner}
                      </span>
                    ) : (
                      c.shared && <UsersIcon className="size-3.5" aria-label="已共用" />
                    )}
                  </span>
                )}
              </a>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </ContextMenuTrigger>
        <ContextMenuContent className="min-w-52">
          {mine && (
            <ContextMenuGroup>
              <ContextMenuItem onSelect={() => void autoTitle(c)}>
                <SparklesIcon /> 自動命名
              </ContextMenuItem>
              <ContextMenuItem onSelect={() => setRenaming(c)}>
                <PencilIcon /> 重新命名
              </ContextMenuItem>
            </ContextMenuGroup>
          )}
          <ContextMenuGroup>
            {!c.archived && (
              <ContextMenuItem onSelect={() => void mark(c, { pinned: !c.pinned })}>
                {c.pinned ? <PinOffIcon /> : <PinIcon />} {c.pinned ? '取消固定' : '固定'}
              </ContextMenuItem>
            )}
            <ContextMenuItem onSelect={() => window.open(convUrl(c.id), '_blank', 'noopener')}>
              <ExternalLinkIcon /> 在新分頁開啟
            </ContextMenuItem>
          </ContextMenuGroup>
          <ContextMenuSeparator />
          <ContextMenuGroup>
            {mine && (
              <ContextMenuItem onSelect={() => void patch(c, { shared: !c.shared })}>
                <UsersIcon /> {c.shared ? '取消共用' : '共用給所有人'}
              </ContextMenuItem>
            )}
            <ContextMenuItem onSelect={() => void copyText(convUrl(c.id)).then(() => notify('已複製連結'))}>
              <LinkIcon /> 複製連結
            </ContextMenuItem>
            <ContextMenuItem onSelect={() => void fork(c)}>
              <CopyPlusIcon /> 複製成我的對話
            </ContextMenuItem>
          </ContextMenuGroup>
          <ContextMenuSeparator />
          <ContextMenuGroup>
            <ContextMenuSub>
              <ContextMenuSubTrigger>
                <DownloadIcon /> 匯出
              </ContextMenuSubTrigger>
              <ContextMenuSubContent>
                <ContextMenuItem onSelect={() => void exportAs(c, 'md')}>Markdown（.md）</ContextMenuItem>
                <ContextMenuItem onSelect={() => void exportAs(c, 'json')}>JSON（完整資料）</ContextMenuItem>
              </ContextMenuSubContent>
            </ContextMenuSub>
            <ContextMenuItem onSelect={() => void copyMarkdown(c)}>
              <ClipboardCopyIcon /> 複製內容（Markdown）
            </ContextMenuItem>
          </ContextMenuGroup>
          <ContextMenuSeparator />
          <ContextMenuGroup>
            <ContextMenuItem onSelect={() => void mark(c, { archived: !c.archived })}>
              {c.archived ? <ArchiveRestoreIcon /> : <ArchiveIcon />} {c.archived ? '取消封存' : '封存'}
            </ContextMenuItem>
            {mine && (
              <ContextMenuItem variant="destructive" onSelect={() => void remove(c)}>
                <Trash2Icon /> 刪除
              </ContextMenuItem>
            )}
          </ContextMenuGroup>
        </ContextMenuContent>
      </ContextMenu>
    )
  }

  const group = (label: string, list: ConvSummary[], empty?: string) =>
    (list.length > 0 || empty) && (
      <SidebarGroup>
        <SidebarGroupLabel>{label}</SidebarGroupLabel>
        <SidebarGroupContent>
          <SidebarMenu>
            {list.length === 0 && <div className="px-2 py-1 text-xs text-muted-foreground">{empty}</div>}
            {list.map(item)}
          </SidebarMenu>
        </SidebarGroupContent>
      </SidebarGroup>
    )

  /** A group that stays closed until asked for, for conversations that would otherwise crowd out the rest. */
  const folded = (label: string, list: ConvSummary[], open: boolean, setOpen: (open: boolean) => void) =>
    list.length > 0 && (
      <SidebarGroup>
        <SidebarGroupLabel asChild>
          <button type="button" onClick={() => setOpen(!open)} aria-expanded={open}>
            <ChevronRightIcon className={cn('mr-1 transition-transform', open && 'rotate-90')} />
            {label}（{list.length}）{!open && list.some((c) => c.running) && <Spinner className="ml-auto size-3.5" aria-label="生成中" />}
          </button>
        </SidebarGroupLabel>
        {open && (
          <SidebarGroupContent>
            <SidebarMenu>{list.map(item)}</SidebarMenu>
          </SidebarGroupContent>
        )}
      </SidebarGroup>
    )

  const q = query.trim().toLowerCase()
  const active = convs.filter((c) => !c.archived)
  const archived = convs.filter((c) => c.archived)
  const unpinned = active.filter((c) => !c.pinned)
  // A schedule adds a conversation every run, so its own get a group of their own; pin one to keep it in sight.
  const own = unpinned.filter((c) => c.owner_id === me.id)
  const scheduled = own.filter((c) => c.scheduled)

  return (
    <>
      <SidebarGroup className="pb-0">
        <InputGroup>
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜尋對話標題" aria-label="搜尋對話標題" />
        </InputGroup>
      </SidebarGroup>
      {q ? (
        // Searching looks everywhere, archived included.
        group(
          '搜尋結果',
          convs.filter((c) => c.title.toLowerCase().includes(q)),
          '沒有符合的對話',
        )
      ) : (
        <>
          {group(
            '已固定',
            active.filter((c) => c.pinned),
          )}
          {group(
            '我的對話',
            own.filter((c) => !c.scheduled),
            '還沒有對話',
          )}
          {group(
            '其他人共用的',
            unpinned.filter((c) => c.owner_id !== me.id),
          )}
          {folded('排程產生的', scheduled, showScheduled, setShowScheduled)}
          {folded('已封存', archived, showArchived, setShowArchived)}
        </>
      )}

      {renaming && (
        <RenameDialog
          conv={renaming}
          onClose={() => setRenaming(null)}
          onSave={(title) => {
            void patch(renaming, { title })
            setRenaming(null)
          }}
        />
      )}
    </>
  )
}

function RenameDialog(props: { conv: ConvSummary; onClose: () => void; onSave: (title: string) => void }) {
  const [title, setTitle] = useState(props.conv.title)
  function submit(e: FormEvent) {
    e.preventDefault()
    if (title.trim()) props.onSave(title.trim())
  }
  return (
    <Dialog open onOpenChange={(open) => !open && props.onClose()}>
      <DialogContent>
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>重新命名</DialogTitle>
            <DialogDescription>替這個對話取一個好找的名字。</DialogDescription>
          </DialogHeader>
          <Input value={title} onChange={(e) => setTitle(e.target.value)} aria-label="對話名稱" maxLength={200} autoFocus required />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={props.onClose}>
              取消
            </Button>
            <Button type="submit">儲存</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
