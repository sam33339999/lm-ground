import {
  DramaIcon,
  PaletteIcon,
  PencilIcon,
  PlugZapIcon,
  ServerIcon,
  SlidersHorizontalIcon,
  Trash2Icon,
  UserIcon,
  UsersIcon,
  WrenchIcon,
  type LucideIcon,
} from 'lucide-react'
import { useTheme } from 'next-themes'
import { Fragment, useEffect, useState, type FormEvent } from 'react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { attempt, IconButton, notify, useConfirm } from '@/lib/app'

import { api, type Bootstrap, type EffortFormat, type Endpoint, type Prefs, type SearchResult, type Soul, type Tool, type User } from './api'

interface EndpointForm {
  id: number | null
  name: string
  base_url: string
  api_key: string
  shared: boolean
  effort_format: EffortFormat
}

const emptyForm: EndpointForm = { id: null, name: '', base_url: '', api_key: '', shared: true, effort_format: 'reasoning_effort' }

const fontSizes = [12, 13, 14, 15, 16, 17, 18, 20, 22, 24]

interface Section {
  id: string
  label: string
  icon: LucideIcon
}

const personalSections: Section[] = [
  { id: 'appearance', label: '外觀', icon: PaletteIcon },
  { id: 'endpoints', label: '端點', icon: ServerIcon },
  { id: 'souls', label: '人設', icon: DramaIcon },
  { id: 'tools', label: '工具', icon: WrenchIcon },
  { id: 'account', label: '帳號', icon: UserIcon },
]
const adminSections: Section[] = [
  { id: 'site', label: '站台預設', icon: SlidersHorizontalIcon },
  { id: 'users', label: '使用者', icon: UsersIcon },
]

export function Settings(props: {
  me: User
  endpoints: Endpoint[]
  souls: Soul[]
  tools: Tool[]
  boot: Bootstrap
  onBootChanged: (patch: Partial<Bootstrap>) => void
  onEndpointsChanged: () => void
  onSoulsChanged: () => void
  onToolsChanged: () => void
  onClose: () => void
}) {
  const { me, boot } = props
  const groups = [{ label: '個人', sections: personalSections }, ...(me.is_admin ? [{ label: '管理', sections: adminSections }] : [])]
  return (
    <Dialog open onOpenChange={(open) => !open && props.onClose()}>
      <DialogContent className="flex h-[min(85vh,46rem)] flex-col gap-0 overflow-hidden p-0 sm:max-w-4xl">
        <DialogHeader className="border-b px-5 py-4">
          <DialogTitle>設定</DialogTitle>
          <DialogDescription>個人設定只影響自己；管理區的站台預設會套用到沒有自行設定的人。</DialogDescription>
        </DialogHeader>
        <Tabs defaultValue="appearance" orientation="vertical" className="min-h-0 flex-1 gap-0 max-sm:flex-col">
          <TabsList className="w-44 group-data-vertical/tabs:h-auto shrink-0 self-stretch justify-start gap-0.5 rounded-none border-r bg-transparent p-3 max-sm:w-full max-sm:border-r-0 max-sm:border-b">
            {groups.map((group) => (
              <Fragment key={group.label}>
                <div className="w-full px-2 pt-3 pb-1 text-xs text-muted-foreground first:pt-0">{group.label}</div>
                {group.sections.map((sec) => (
                  <TabsTrigger key={sec.id} value={sec.id} className="h-8 flex-none px-2 data-active:bg-muted">
                    <sec.icon /> {sec.label}
                  </TabsTrigger>
                ))}
              </Fragment>
            ))}
          </TabsList>
          <div className="min-w-0 flex-1 overflow-y-auto p-5">
            <TabsContent value="appearance">
              <AppearanceTab boot={boot} onPrefsChanged={(prefs) => props.onBootChanged({ prefs })} />
            </TabsContent>
            <TabsContent value="endpoints" className="flex flex-col gap-6">
              <EndpointsTab me={me} endpoints={props.endpoints} onChanged={props.onEndpointsChanged} />
            </TabsContent>
            <TabsContent value="souls" className="flex flex-col gap-6">
              <SoulsTab me={me} souls={props.souls} onChanged={props.onSoulsChanged} />
            </TabsContent>
            <TabsContent value="tools" className="flex flex-col gap-6">
              <ToolsTab me={me} tools={props.tools} onChanged={props.onToolsChanged} />
            </TabsContent>
            <TabsContent value="account">
              <AccountTab me={me} />
            </TabsContent>
            {me.is_admin && (
              <>
                <TabsContent value="site">
                  <SiteTab boot={boot} onBootChanged={props.onBootChanged} />
                </TabsContent>
                <TabsContent value="users" className="flex flex-col gap-6">
                  <UsersTab me={me} />
                </TabsContent>
              </>
            )}
          </div>
        </Tabs>
      </DialogContent>
    </Dialog>
  )
}

function FontSizeSelect(props: { id: string; value: string; onChange: (value: string) => void; inherit?: string }) {
  return (
    <Select value={props.value} onValueChange={props.onChange}>
      <SelectTrigger id={props.id} className="w-56">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {props.inherit && <SelectItem value="site">{props.inherit}</SelectItem>}
        {fontSizes.map((px) => (
          <SelectItem key={px} value={String(px)}>
            {px} px
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function AppearanceTab({ boot, onPrefsChanged }: { boot: Bootstrap; onPrefsChanged: (prefs: Prefs) => void }) {
  const { theme, setTheme } = useTheme()

  async function setFontSize(value: string) {
    const prefs: Prefs = { ...boot.prefs, font_size: value === 'site' ? null : Number(value) }
    const saved = await attempt(() => api<Prefs>('PUT', '/api/prefs', prefs))
    if (saved) onPrefsChanged(saved)
  }

  return (
    <FieldSet>
      <FieldLegend>外觀</FieldLegend>
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="pref-font-size">字體大小</FieldLabel>
          <FontSizeSelect
            id="pref-font-size"
            value={boot.prefs.font_size == null ? 'site' : String(boot.prefs.font_size)}
            onChange={(v) => void setFontSize(v)}
            inherit={`跟隨站台預設（${boot.site_prefs.font_size} px）`}
          />
          <FieldDescription>整個介面會等比例縮放，跟著你的帳號走，換裝置也一樣。</FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor="pref-theme">主題</FieldLabel>
          <Select value={theme ?? 'system'} onValueChange={setTheme}>
            <SelectTrigger id="pref-theme" className="w-56">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="system">跟隨系統</SelectItem>
              <SelectItem value="light">淺色</SelectItem>
              <SelectItem value="dark">深色</SelectItem>
            </SelectContent>
          </Select>
          <FieldDescription>主題只記在這個瀏覽器。</FieldDescription>
        </Field>
      </FieldGroup>
    </FieldSet>
  )
}

function SiteTab({ boot, onBootChanged }: { boot: Bootstrap; onBootChanged: (patch: Partial<Bootstrap>) => void }) {
  async function update(body: { allow_signup?: boolean; default_prefs?: Prefs }) {
    const saved = await attempt(() => api<Pick<Bootstrap, 'allow_signup' | 'site_prefs'>>('PUT', '/api/admin/settings', body))
    if (saved) onBootChanged(saved)
  }

  return (
    <FieldSet>
      <FieldLegend>站台預設</FieldLegend>
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="site-font-size">預設字體大小</FieldLabel>
          <FontSizeSelect
            id="site-font-size"
            value={String(boot.site_prefs.font_size)}
            onChange={(v) => void update({ default_prefs: { ...boot.site_prefs, font_size: Number(v) } })}
          />
          <FieldDescription>套用到登入頁，以及沒有在「外觀」自行設定字體大小的使用者。</FieldDescription>
        </Field>
        <Field orientation="horizontal">
          <Switch id="allow-signup" checked={boot.allow_signup} onCheckedChange={(v) => void update({ allow_signup: v })} />
          <FieldContent>
            <FieldLabel htmlFor="allow-signup">開放自行註冊</FieldLabel>
            <FieldDescription>關閉後只能由管理員在「使用者」建立帳號。</FieldDescription>
          </FieldContent>
        </Field>
      </FieldGroup>
    </FieldSet>
  )
}

function EndpointsTab({ me, endpoints, onChanged }: { me: User; endpoints: Endpoint[]; onChanged: () => void }) {
  const confirm = useConfirm()
  const [form, setForm] = useState<EndpointForm>(emptyForm)
  const [busy, setBusy] = useState(false)

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    const body = {
      name: form.name,
      base_url: form.base_url,
      shared: form.shared,
      effort_format: form.effort_format,
      // When editing, an empty key field means "keep the stored key".
      api_key: form.id != null && form.api_key === '' ? undefined : form.api_key,
    }
    const saved = await attempt(() =>
      form.id == null ? api('POST', '/api/endpoints', body) : api('PUT', `/api/endpoints/${form.id}`, body),
    )
    setBusy(false)
    if (saved) {
      setForm(emptyForm)
      onChanged()
    }
  }

  async function test(ep: Endpoint) {
    const models = await attempt(() => api<string[]>('GET', `/api/endpoints/${ep.id}/models`))
    if (models) notify(`「${ep.name}」連線成功，共 ${models.length} 個模型`)
  }

  async function remove(ep: Endpoint) {
    const ok = await confirm({
      title: `刪除端點「${ep.name}」？`,
      description: '使用它的對話欄位將無法再生成回應。',
      action: '刪除',
      destructive: true,
    })
    if (ok && (await attempt(() => api('DELETE', `/api/endpoints/${ep.id}`)))) {
      if (form.id === ep.id) setForm(emptyForm)
      onChanged()
    }
  }

  return (
    <>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>名稱</TableHead>
            <TableHead>Base URL</TableHead>
            <TableHead>可見範圍</TableHead>
            <TableHead className="text-right">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {endpoints.length === 0 && (
            <TableRow>
              <TableCell colSpan={4} className="text-muted-foreground">
                還沒有端點，請在下方新增。
              </TableCell>
            </TableRow>
          )}
          {endpoints.map((ep) => {
            const editable = ep.owner_id === me.id || me.is_admin
            return (
              <TableRow key={ep.id}>
                <TableCell className="font-medium">{ep.name}</TableCell>
                <TableCell className="font-mono text-xs break-all whitespace-normal">
                  {ep.base_url}
                  {ep.has_key && <div className="text-muted-foreground">Key：{ep.key_hint}</div>}
                </TableCell>
                <TableCell>
                  <Badge variant={ep.shared ? 'secondary' : 'outline'}>{ep.shared ? `共用（${ep.owner}）` : '私人'}</Badge>
                </TableCell>
                <TableCell className="text-right whitespace-nowrap">
                  <IconButton label={`測試 ${ep.name} 的連線`} onClick={() => void test(ep)}>
                    <PlugZapIcon />
                  </IconButton>
                  {editable && (
                    <>
                      <IconButton
                        label={`編輯 ${ep.name}`}
                        onClick={() => setForm({ id: ep.id, name: ep.name, base_url: ep.base_url, api_key: '', shared: ep.shared, effort_format: ep.effort_format })}
                      >
                        <PencilIcon />
                      </IconButton>
                      <IconButton label={`刪除 ${ep.name}`} onClick={() => void remove(ep)}>
                        <Trash2Icon />
                      </IconButton>
                    </>
                  )}
                </TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>

      <form onSubmit={save}>
        <FieldSet>
          <FieldLegend>{form.id == null ? '新增端點' : '編輯端點'}</FieldLegend>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="ep-name">名稱</FieldLabel>
              <Input id="ep-name" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="例如 GPU 主機 vLLM" required />
            </Field>
            <Field>
              <FieldLabel htmlFor="ep-url">Base URL</FieldLabel>
              <Input
                id="ep-url"
                value={form.base_url}
                onChange={(e) => setForm({ ...form, base_url: e.target.value })}
                placeholder="http://192.168.1.10:8000/v1"
                required
              />
              <FieldDescription>OpenAI 相容的位址，通常以 /v1 結尾。</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="ep-key">API Key</FieldLabel>
              <Input
                id="ep-key"
                type="password"
                value={form.api_key}
                onChange={(e) => setForm({ ...form, api_key: e.target.value })}
                placeholder={form.id != null ? '留空表示不變更' : '選填'}
                autoComplete="off"
              />
              <FieldDescription>加密後存在伺服器端，不會回傳到瀏覽器；儲存後只顯示頭尾幾碼。</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="ep-effort-format">思考強度格式</FieldLabel>
              <Select value={form.effort_format} onValueChange={(v) => setForm({ ...form, effort_format: v as EffortFormat })}>
                <SelectTrigger id="ep-effort-format">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="reasoning_effort">reasoning_effort（OpenAI、Ollama、DeepSeek、vLLM）</SelectItem>
                  <SelectItem value="reasoning">reasoning.effort（OpenRouter）</SelectItem>
                </SelectContent>
              </Select>
              <FieldDescription>對話中為模型設定思考強度時，用哪個欄位送給這個端點。沒有設定思考強度時不會送出。</FieldDescription>
            </Field>
            <Field orientation="horizontal">
              <Checkbox id="ep-shared" checked={form.shared} onCheckedChange={(v) => setForm({ ...form, shared: v === true })} />
              <FieldContent>
                <FieldLabel htmlFor="ep-shared">共用給所有使用者</FieldLabel>
                <FieldDescription>取消勾選則只有自己能用。</FieldDescription>
              </FieldContent>
            </Field>
            <Field orientation="horizontal" className="justify-end">
              {form.id != null && (
                <Button type="button" variant="outline" onClick={() => setForm(emptyForm)}>
                  取消編輯
                </Button>
              )}
              <Button type="submit" disabled={busy}>
                {form.id == null ? '新增' : '儲存'}
              </Button>
            </Field>
          </FieldGroup>
        </FieldSet>
      </form>
    </>
  )
}

interface SoulForm {
  id: number | null
  name: string
  prompt: string
  shared: boolean
}

const emptySoul: SoulForm = { id: null, name: '', prompt: '', shared: false }

function SoulsTab({ me, souls, onChanged }: { me: User; souls: Soul[]; onChanged: () => void }) {
  const confirm = useConfirm()
  const [form, setForm] = useState<SoulForm>(emptySoul)
  const [busy, setBusy] = useState(false)

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    const body = { name: form.name, prompt: form.prompt, shared: form.shared }
    const saved = await attempt(() => (form.id == null ? api('POST', '/api/souls', body) : api('PUT', `/api/souls/${form.id}`, body)))
    setBusy(false)
    if (saved) {
      setForm(emptySoul)
      onChanged()
    }
  }

  async function remove(soul: Soul) {
    const ok = await confirm({
      title: `刪除人設「${soul.name}」？`,
      description: '已經套用這個人設的對話不受影響，它們保有自己的 system prompt。',
      action: '刪除',
      destructive: true,
    })
    if (ok && (await attempt(() => api('DELETE', `/api/souls/${soul.id}`)))) {
      if (form.id === soul.id) setForm(emptySoul)
      onChanged()
    }
  }

  return (
    <>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>名稱</TableHead>
            <TableHead>內容</TableHead>
            <TableHead>可見範圍</TableHead>
            <TableHead className="text-right">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {souls.length === 0 && (
            <TableRow>
              <TableCell colSpan={4} className="text-muted-foreground">
                還沒有人設。人設是一段可重複使用的 system prompt，開始對話時可以直接選用。
              </TableCell>
            </TableRow>
          )}
          {souls.map((soul) => {
            const editable = soul.owner_id === me.id || me.is_admin
            return (
              <TableRow key={soul.id}>
                <TableCell className="font-medium whitespace-nowrap">{soul.name}</TableCell>
                <TableCell className="max-w-64 truncate text-muted-foreground">{soul.prompt}</TableCell>
                <TableCell>
                  <Badge variant={soul.shared ? 'secondary' : 'outline'}>{soul.shared ? `共用（${soul.owner}）` : '私人'}</Badge>
                </TableCell>
                <TableCell className="text-right whitespace-nowrap">
                  {editable && (
                    <>
                      <IconButton
                        label={`編輯 ${soul.name}`}
                        onClick={() => setForm({ id: soul.id, name: soul.name, prompt: soul.prompt, shared: soul.shared })}
                      >
                        <PencilIcon />
                      </IconButton>
                      <IconButton label={`刪除 ${soul.name}`} onClick={() => void remove(soul)}>
                        <Trash2Icon />
                      </IconButton>
                    </>
                  )}
                </TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>

      <form onSubmit={save}>
        <FieldSet>
          <FieldLegend>{form.id == null ? '新增人設' : '編輯人設'}</FieldLegend>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="soul-name">名稱</FieldLabel>
              <Input id="soul-name" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="例如 嚴謹的程式審查員" required />
            </Field>
            <Field>
              <FieldLabel htmlFor="soul-prompt">人設內容（system prompt）</FieldLabel>
              <Textarea
                id="soul-prompt"
                rows={8}
                value={form.prompt}
                onChange={(e) => setForm({ ...form, prompt: e.target.value })}
                placeholder="你是一位……"
                className="max-h-80"
                required
              />
              <FieldDescription>套用時會複製到對話裡，之後修改人設不會改動既有的對話。</FieldDescription>
            </Field>
            <Field orientation="horizontal">
              <Checkbox id="soul-shared" checked={form.shared} onCheckedChange={(v) => setForm({ ...form, shared: v === true })} />
              <FieldContent>
                <FieldLabel htmlFor="soul-shared">共用給所有使用者</FieldLabel>
                <FieldDescription>取消勾選則只有自己能用。</FieldDescription>
              </FieldContent>
            </Field>
            <Field orientation="horizontal" className="justify-end">
              {form.id != null && (
                <Button type="button" variant="outline" onClick={() => setForm(emptySoul)}>
                  取消編輯
                </Button>
              )}
              <Button type="submit" disabled={busy}>
                {form.id == null ? '新增' : '儲存'}
              </Button>
            </Field>
          </FieldGroup>
        </FieldSet>
      </form>
    </>
  )
}

interface ToolForm {
  id: number | null
  name: string
  provider: Tool['provider']
  base_url: string
  api_key: string
  count: string
  shared: boolean
}

const emptyTool: ToolForm = { id: null, name: '', provider: 'deepseek', base_url: '', api_key: '', count: '5', shared: true }
const providers: Record<Tool['provider'], { label: string; hint: string; urlPlaceholder: string }> = {
  deepseek: { label: 'DeepSeek Search API', hint: '需要 DeepSeek 的 API Key，依搜尋次數計費。', urlPlaceholder: '預設 https://api.deepseek.com' },
  searxng: { label: 'SearXNG（自架）', hint: '不需要金鑰；SearXNG 的 settings.yml 需在 search.formats 加入 json。', urlPlaceholder: 'http://192.168.1.10:8080' },
}

function ToolsTab({ me, tools, onChanged }: { me: User; tools: Tool[]; onChanged: () => void }) {
  const confirm = useConfirm()
  const [form, setForm] = useState<ToolForm>(emptyTool)
  const [busy, setBusy] = useState(false)
  const provider = providers[form.provider]

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    const body = {
      name: form.name,
      provider: form.provider,
      base_url: form.base_url,
      count: Number(form.count) || 5,
      shared: form.shared,
      // When editing, an empty key field means "keep the stored key".
      api_key: form.id != null && form.api_key === '' ? undefined : form.api_key,
    }
    const saved = await attempt(() => (form.id == null ? api('POST', '/api/tools', body) : api('PUT', `/api/tools/${form.id}`, body)))
    setBusy(false)
    if (saved) {
      setForm(emptyTool)
      onChanged()
    }
  }

  async function test(tool: Tool) {
    const results = await attempt(() => api<SearchResult[]>('POST', `/api/tools/${tool.id}/test`, {}))
    if (results) notify(`「${tool.name}」搜尋成功，取得 ${results.length} 筆結果`)
  }

  async function remove(tool: Tool) {
    const ok = await confirm({
      title: `刪除工具「${tool.name}」？`,
      description: '啟用它的對話之後將不再提供這個工具給模型。',
      action: '刪除',
      destructive: true,
    })
    if (ok && (await attempt(() => api('DELETE', `/api/tools/${tool.id}`)))) {
      if (form.id === tool.id) setForm(emptyTool)
      onChanged()
    }
  }

  return (
    <>
      <p className="text-sm text-muted-foreground">
        工具由伺服器代替模型執行，再把結果交回模型，所以本地模型也能上網搜尋。模型需支援 function calling；在對話輸入框的「工具」選單啟用。
      </p>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>名稱</TableHead>
            <TableHead>搜尋服務</TableHead>
            <TableHead>可見範圍</TableHead>
            <TableHead className="text-right">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {tools.length === 0 && (
            <TableRow>
              <TableCell colSpan={4} className="text-muted-foreground">
                還沒有工具，請在下方新增網路搜尋。
              </TableCell>
            </TableRow>
          )}
          {tools.map((tool) => {
            const editable = tool.owner_id === me.id || me.is_admin
            return (
              <TableRow key={tool.id}>
                <TableCell className="font-medium">{tool.name}</TableCell>
                <TableCell>
                  {providers[tool.provider]?.label ?? tool.provider}
                  {tool.has_key && <div className="font-mono text-xs break-all whitespace-normal text-muted-foreground">Key：{tool.key_hint}</div>}
                </TableCell>
                <TableCell>
                  <Badge variant={tool.shared ? 'secondary' : 'outline'}>{tool.shared ? `共用（${tool.owner}）` : '私人'}</Badge>
                </TableCell>
                <TableCell className="text-right whitespace-nowrap">
                  <IconButton label={`測試 ${tool.name}`} onClick={() => void test(tool)}>
                    <PlugZapIcon />
                  </IconButton>
                  {editable && (
                    <>
                      <IconButton
                        label={`編輯 ${tool.name}`}
                        onClick={() =>
                          setForm({ id: tool.id, name: tool.name, provider: tool.provider, base_url: tool.base_url, api_key: '', count: String(tool.count), shared: tool.shared })
                        }
                      >
                        <PencilIcon />
                      </IconButton>
                      <IconButton label={`刪除 ${tool.name}`} onClick={() => void remove(tool)}>
                        <Trash2Icon />
                      </IconButton>
                    </>
                  )}
                </TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>

      <form onSubmit={save}>
        <FieldSet>
          <FieldLegend>{form.id == null ? '新增網路搜尋工具' : '編輯工具'}</FieldLegend>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="tool-name">名稱</FieldLabel>
              <Input id="tool-name" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="例如 網路搜尋" required />
            </Field>
            <Field>
              <FieldLabel htmlFor="tool-provider">搜尋服務</FieldLabel>
              <Select value={form.provider} onValueChange={(v) => setForm({ ...form, provider: v as Tool['provider'] })}>
                <SelectTrigger id="tool-provider">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {Object.entries(providers).map(([id, p]) => (
                    <SelectItem key={id} value={id}>
                      {p.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <FieldDescription>{provider.hint}</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="tool-url">Base URL</FieldLabel>
              <Input
                id="tool-url"
                value={form.base_url}
                onChange={(e) => setForm({ ...form, base_url: e.target.value })}
                placeholder={provider.urlPlaceholder}
                required={form.provider === 'searxng'}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="tool-key">API Key</FieldLabel>
              <Input
                id="tool-key"
                type="password"
                value={form.api_key}
                onChange={(e) => setForm({ ...form, api_key: e.target.value })}
                placeholder={form.id != null ? '留空表示不變更' : form.provider === 'searxng' ? '選填' : '必填'}
                autoComplete="off"
              />
              <FieldDescription>加密後存在伺服器端，不會回傳到瀏覽器；儲存後只顯示頭尾幾碼。</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="tool-count">每次搜尋交給模型的結果數</FieldLabel>
              <Input id="tool-count" type="number" min="1" max="10" step="1" value={form.count} onChange={(e) => setForm({ ...form, count: e.target.value })} className="w-28" />
            </Field>
            <Field orientation="horizontal">
              <Checkbox id="tool-shared" checked={form.shared} onCheckedChange={(v) => setForm({ ...form, shared: v === true })} />
              <FieldContent>
                <FieldLabel htmlFor="tool-shared">共用給所有使用者</FieldLabel>
                <FieldDescription>共用後其他人的搜尋也會使用這組金鑰。</FieldDescription>
              </FieldContent>
            </Field>
            <Field orientation="horizontal" className="justify-end">
              {form.id != null && (
                <Button type="button" variant="outline" onClick={() => setForm(emptyTool)}>
                  取消編輯
                </Button>
              )}
              <Button type="submit" disabled={busy}>
                {form.id == null ? '新增' : '儲存'}
              </Button>
            </Field>
          </FieldGroup>
        </FieldSet>
      </form>
    </>
  )
}

function AccountTab({ me }: { me: User }) {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')

  async function save(e: FormEvent) {
    e.preventDefault()
    if (await attempt(() => api('POST', '/api/auth/password', { current, new: next }))) {
      setCurrent('')
      setNext('')
      notify('密碼已更新')
    }
  }

  return (
    <form onSubmit={save} className="flex flex-col gap-4">
      <p className="text-sm">
        登入帳號：<span className="font-medium">{me.username}</span> {me.is_admin && <Badge variant="secondary">管理員</Badge>}
      </p>
      <FieldSet>
        <FieldLegend>變更密碼</FieldLegend>
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="pw-current">目前的密碼</FieldLabel>
            <Input id="pw-current" type="password" value={current} onChange={(e) => setCurrent(e.target.value)} autoComplete="current-password" required />
          </Field>
          <Field>
            <FieldLabel htmlFor="pw-new">新密碼</FieldLabel>
            <Input id="pw-new" type="password" value={next} onChange={(e) => setNext(e.target.value)} autoComplete="new-password" minLength={6} required />
          </Field>
          <Field orientation="horizontal" className="justify-end">
            <Button type="submit">更新密碼</Button>
          </Field>
        </FieldGroup>
      </FieldSet>
    </form>
  )
}

function UsersTab({ me }: { me: User }) {
  const confirm = useConfirm()
  const [users, setUsers] = useState<User[]>([])
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')

  async function reload() {
    const list = await attempt(() => api<User[]>('GET', '/api/admin/users'))
    if (list) setUsers(list)
  }
  useEffect(() => {
    void reload()
  }, [])

  async function create(e: FormEvent) {
    e.preventDefault()
    if (await attempt(() => api('POST', '/api/admin/users', { username, password }))) {
      setUsername('')
      setPassword('')
      void reload()
    }
  }

  async function remove(u: User) {
    const ok = await confirm({
      title: `刪除使用者「${u.username}」？`,
      description: '其所有對話與端點會一併刪除，無法復原。',
      action: '刪除',
      destructive: true,
    })
    if (ok && (await attempt(() => api('DELETE', `/api/admin/users/${u.id}`)))) void reload()
  }

  return (
    <>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>帳號</TableHead>
            <TableHead>角色</TableHead>
            <TableHead className="text-right">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {users.map((u) => (
            <TableRow key={u.id}>
              <TableCell className="font-medium">{u.username}</TableCell>
              <TableCell>{u.is_admin ? '管理員' : '使用者'}</TableCell>
              <TableCell className="text-right">
                {u.id !== me.id && (
                  <IconButton label={`刪除使用者 ${u.username}`} onClick={() => void remove(u)}>
                    <Trash2Icon />
                  </IconButton>
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <form onSubmit={create}>
        <FieldSet>
          <FieldLegend>建立帳號</FieldLegend>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="new-username">帳號</FieldLabel>
              <Input id="new-username" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" required />
            </Field>
            <Field>
              <FieldLabel htmlFor="new-password">初始密碼</FieldLabel>
              <Input id="new-password" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" minLength={6} required />
            </Field>
            <Field orientation="horizontal" className="justify-end">
              <Button type="submit">建立</Button>
            </Field>
          </FieldGroup>
        </FieldSet>
      </form>
    </>
  )
}
