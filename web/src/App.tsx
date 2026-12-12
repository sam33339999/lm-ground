import {
  BookmarkIcon,
  CalendarClockIcon,
  ChevronsUpDownIcon,
  CircleUserIcon,
  GaugeIcon,
  LogOutIcon,
  MessageSquareIcon,
  PlusIcon,
  ScrollTextIcon,
  ServerIcon,
  SettingsIcon,
  ShieldAlertIcon,
} from 'lucide-react'
import { useTheme } from 'next-themes'
import { useCallback, useEffect, useState } from 'react'

import { PageHeader } from '@/components/page-header'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
} from '@/components/ui/sidebar'
import { Logo } from '@/components/logo'
import { attempt } from '@/lib/app'
import { cache } from '@/lib/cache'

import { api, type Bootstrap, type ConvDetail, type ConvSummary, type Endpoint, type Soul, type Tool } from './api'
import { Auth } from './Auth'
import { Chat, lastTargets, lastTools, setDraft } from './Chat'
import { ConversationList } from './ConversationList'
import { Prompts } from './Prompts'
import { Requests } from './Requests'
import { Schedules } from './Schedules'
import { Settings } from './Settings'
import { Stats } from './Stats'

// The current view lives in the URL hash (#/c/12, #/stats) so a shared conversation can be linked to.
type Route = { view: 'home' } | { view: 'conv'; id: string } | { view: 'stats' } | { view: 'prompts'; id: number | null } | { view: 'requests'; id: number | null } | { view: 'schedules'; id: number | null }

function readRoute(): Route {
  const m = location.hash.match(/^#\/c\/([0-9A-Za-z]{26})$/)
  if (m) return { view: 'conv', id: m[1].toUpperCase() }
  const prompt = location.hash.match(/^#\/prompts(?:\/(\d+))?$/)
  if (prompt) return { view: 'prompts', id: prompt[1] ? Number(prompt[1]) : null }
  const req = location.hash.match(/^#\/requests(?:\/(\d+))?$/)
  if (req) return { view: 'requests', id: req[1] ? Number(req[1]) : null }
  const sched = location.hash.match(/^#\/schedules(?:\/(\d+))?$/)
  if (sched) return { view: 'schedules', id: sched[1] ? Number(sched[1]) : null }
  return location.hash === '#/stats' ? { view: 'stats' } : { view: 'home' }
}

export function App() {
  const [boot, setBoot] = useState<Bootstrap | null>(null)
  const [bootError, setBootError] = useState('')
  const [endpoints, setEndpoints] = useState<Endpoint[]>([])
  const [souls, setSouls] = useState<Soul[]>([])
  const [tools, setTools] = useState<Tool[]>([])
  const [convs, setConvs] = useState<ConvSummary[]>([])
  const [route, setRoute] = useState<Route>(readRoute)
  const currentId = route.view === 'conv' ? route.id : null
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [syncToken, setSyncToken] = useState(0)
  const { theme, setTheme } = useTheme()
  const me = boot?.user ?? null
  const meId = me?.id

  const loadBoot = useCallback(() => {
    api<Bootstrap>('GET', '/api/bootstrap')
      .then(setBoot)
      .catch((e: Error) => setBootError(e.message))
  }, [])
  const refreshConvs = useCallback(async () => {
    const list = await attempt(() => api<ConvSummary[]>('GET', '/api/conversations'))
    if (list) {
      setConvs(list)
      if (meId != null) cache.setList(meId, list)
    }
  }, [meId])
  const listChanged = useCallback(() => void refreshConvs(), [refreshConvs])
  // While something is generating in the background, keep checking so its indicator clears when it finishes.
  const anyRunning = convs.some((c) => c.running)
  useEffect(() => {
    if (!anyRunning) return
    const timer = window.setInterval(listChanged, 3000)
    return () => window.clearInterval(timer)
  }, [anyRunning, listChanged])
  const refreshEndpoints = useCallback(async () => {
    const list = await attempt(() => api<Endpoint[]>('GET', '/api/endpoints'))
    if (list) setEndpoints(list)
  }, [])

  const refreshSouls = useCallback(async () => {
    const list = await attempt(() => api<Soul[]>('GET', '/api/souls'))
    if (list) setSouls(list)
  }, [])

  const refreshTools = useCallback(async () => {
    const list = await attempt(() => api<Tool[]>('GET', '/api/tools'))
    if (list) setTools(list)
  }, [])

  useEffect(loadBoot, [loadBoot])

  useEffect(() => {
    const onUnauthorized = () => setBoot((b) => b && { ...b, user: null })
    const onHash = () => setRoute(readRoute())
    window.addEventListener('lmg:unauthorized', onUnauthorized)
    window.addEventListener('hashchange', onHash)
    return () => {
      window.removeEventListener('lmg:unauthorized', onUnauthorized)
      window.removeEventListener('hashchange', onHash)
    }
  }, [])

  // Every size in the UI is in rem, so the root font size scales the whole app.
  const fontSize = boot ? ((me && boot.prefs.font_size) ?? boot.site_prefs.font_size) : null
  useEffect(() => {
    if (fontSize != null) document.documentElement.style.fontSize = `${fontSize}px`
  }, [fontSize])

  const userId = me?.id
  useEffect(() => {
    if (userId == null) return
    setConvs(cache.getList(userId) ?? []) // shown at once; the server's list replaces it
    void refreshConvs()
    void refreshEndpoints()
    void refreshSouls()
    void refreshTools()
    // Pick up conversations other people shared while this tab was in the background.
    const onFocus = () => void refreshConvs()
    window.addEventListener('focus', onFocus)
    return () => window.removeEventListener('focus', onFocus)
  }, [userId, refreshConvs, refreshEndpoints, refreshSouls, refreshTools])

  const go = useCallback((hash: string) => {
    history.pushState(null, '', hash || location.pathname)
    setRoute(readRoute())
  }, [])
  const open = useCallback((id: string | null) => go(id == null ? '' : `#/c/${id}`), [go])

  if (bootError) {
    return (
      <Empty className="h-full">
        <EmptyHeader>
          <EmptyTitle>無法連線到伺服器</EmptyTitle>
          <EmptyDescription>{bootError}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }
  if (!boot) return null
  if (!me) return <Auth boot={boot} onSignedIn={loadBoot} />

  /** Opens a new conversation, optionally with text already in its input box. */
  async function newConversation(draft?: string) {
    const d = await attempt(() => api<ConvDetail>('POST', '/api/conversations', { targets: lastTargets(), tool_ids: lastTools() }))
    if (d) {
      if (draft) setDraft(d.conversation.id, draft)
      await refreshConvs()
      open(d.conversation.id)
    }
  }

  async function logout() {
    await attempt(() => api('POST', '/api/auth/logout'))
    setConvs([])
    setEndpoints([])
    setSouls([])
    setTools([])
    cache.clear() // do not leave conversations readable on a shared computer
    open(null)
    loadBoot()
  }

  // The request log is an opt-in server feature and only admins can read it.
  const requestLog = boot.request_log && me.is_admin
  return (
    <SidebarProvider>
      <Sidebar>
        <SidebarHeader>
          <a href="#" className="w-fit rounded-lg px-1 pt-1" title="lm-ground">
            <Logo />
          </a>
          <Button onClick={() => void newConversation()}>
            <PlusIcon /> 新對話
          </Button>
        </SidebarHeader>
        <SidebarContent>
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton isActive={route.view === 'prompts'} onClick={() => go('#/prompts')}>
                    <BookmarkIcon />
                    <span>提示詞庫</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton isActive={route.view === 'schedules'} onClick={() => go('#/schedules')}>
                    <CalendarClockIcon />
                    <span>排程</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton isActive={route.view === 'stats'} onClick={() => go('#/stats')}>
                    <GaugeIcon />
                    <span>速度統計</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                {requestLog && (
                  <SidebarMenuItem>
                    <SidebarMenuButton isActive={route.view === 'requests'} onClick={() => go('#/requests')}>
                      <ScrollTextIcon />
                      <span>請求紀錄</span>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                )}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
          <ConversationList
            me={me}
            convs={convs}
            currentId={currentId}
            onOpen={open}
            onChanged={listChanged}
            onTouched={(id) => id === currentId && setSyncToken((n) => n + 1)}
          />
        </SidebarContent>
        <SidebarFooter>
          {boot.request_log && (
            <Alert>
              <ShieldAlertIcon />
              <AlertDescription className="text-xs">
                此伺服器已啟用請求紀錄：管理員可以檢視所有對話送出的內容與模型的回應。
              </AlertDescription>
            </Alert>
          )}
          <SidebarMenu>
            <SidebarMenuItem>
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <SidebarMenuButton aria-label={`帳號選單：${me.username}`}>
                    <CircleUserIcon />
                    <span>{me.username}</span>
                    <ChevronsUpDownIcon className="ml-auto" />
                  </SidebarMenuButton>
                </DropdownMenuTrigger>
                <DropdownMenuContent side="top" align="start" className="min-w-52">
                  <DropdownMenuGroup>
                    <DropdownMenuItem onSelect={() => setSettingsOpen(true)}>
                      <SettingsIcon /> 設定
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuLabel>外觀</DropdownMenuLabel>
                  <DropdownMenuRadioGroup value={theme} onValueChange={setTheme}>
                    <DropdownMenuRadioItem value="system">跟隨系統</DropdownMenuRadioItem>
                    <DropdownMenuRadioItem value="light">淺色</DropdownMenuRadioItem>
                    <DropdownMenuRadioItem value="dark">深色</DropdownMenuRadioItem>
                  </DropdownMenuRadioGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuGroup>
                    <DropdownMenuItem onSelect={() => void logout()}>
                      <LogOutIcon /> 登出
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                </DropdownMenuContent>
              </DropdownMenu>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarFooter>
      </Sidebar>

      {/* clip, not hidden: a hidden box can still be scrolled sideways by focus, which shifts the whole page on a phone. */}
      <SidebarInset className="h-svh min-w-0 overflow-clip">
        {route.view === 'requests' && requestLog ? (
          <Requests openId={route.id} onSelect={(id) => go(id == null ? '#/requests' : `#/requests/${id}`)} />
        ) : route.view === 'prompts' ? (
          <Prompts me={me} openId={route.id} onSelect={(id) => go(id == null ? '#/prompts' : `#/prompts/${id}`)} onUse={(content) => void newConversation(content)} />
        ) : route.view === 'schedules' ? (
          <Schedules
            endpoints={endpoints}
            souls={souls}
            tools={tools}
            openId={route.id}
            onSelect={(id) => go(id == null ? '#/schedules' : `#/schedules/${id}`)}
            onRan={listChanged}
            onOpenSettings={() => setSettingsOpen(true)}
          />
        ) : route.view === 'stats' ? (
          <Stats me={me} onOpen={open} />
        ) : currentId == null ? (
          <>
            <PageHeader>
              <h1 className="font-medium">lm-ground</h1>
            </PageHeader>
            <Empty className="flex-1">
              <EmptyHeader>
                <EmptyMedia variant="icon">{endpoints.length === 0 ? <ServerIcon /> : <MessageSquareIcon />}</EmptyMedia>
                <EmptyTitle>{endpoints.length === 0 ? '還沒有任何 LLM server 端點' : '選擇或建立對話'}</EmptyTitle>
                <EmptyDescription>
                  {endpoints.length === 0 ? '先新增一個 OpenAI 相容的端點，就可以開始測試模型。' : '從左側選擇對話，或建立一個新對話。'}
                </EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                {endpoints.length === 0 ? (
                  <Button onClick={() => setSettingsOpen(true)}>
                    <PlusIcon /> 新增端點
                  </Button>
                ) : (
                  <Button onClick={() => void newConversation()}>
                    <PlusIcon /> 新對話
                  </Button>
                )}
              </EmptyContent>
            </Empty>
          </>
        ) : (
          <Chat
            key={currentId}
            convId={currentId}
            me={me}
            endpoints={endpoints}
            souls={souls}
            tools={tools}
            syncToken={syncToken}
            onListChanged={listChanged}
            onOpen={open}
            onDeleted={() => {
              cache.removeConversation(me.id, currentId)
              open(null)
              void refreshConvs()
            }}
            onOpenSettings={() => setSettingsOpen(true)}
            onOpenRequestLog={requestLog ? (id) => go(`#/requests/${id}`) : undefined}
          />
        )}
      </SidebarInset>

      {settingsOpen && (
        <Settings
          me={me}
          endpoints={endpoints}
          boot={boot}
          onBootChanged={(patch) => setBoot({ ...boot, ...patch })}
          souls={souls}
          tools={tools}
          onToolsChanged={() => void refreshTools()}
          onEndpointsChanged={() => void refreshEndpoints()}
          onSoulsChanged={() => void refreshSouls()}
          onClose={() => setSettingsOpen(false)}
        />
      )}
    </SidebarProvider>
  )
}
