import { CheckIcon, PlusIcon } from 'lucide-react'
import { useEffect, useState } from 'react'

import {
  ModelSelector,
  ModelSelectorContent,
  ModelSelectorEmpty,
  ModelSelectorGroup,
  ModelSelectorInput,
  ModelSelectorItem,
  ModelSelectorList,
  ModelSelectorName,
} from '@/components/ai-elements/model-selector'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'

import { api, type Endpoint } from './api'

/** Lets the user pick one or more models from an endpoint to add as columns. */
export function TargetPicker(props: {
  endpoints: Endpoint[]
  onPick: (endpointId: number, models: string[]) => void
  onClose: () => void
  onOpenSettings: () => void
}) {
  const { endpoints } = props
  const [endpointId, setEndpointId] = useState<number | null>(endpoints[0]?.id ?? null)
  const [models, setModels] = useState<string[] | null>(null)
  const [error, setError] = useState('')
  const [search, setSearch] = useState('')
  const [picked, setPicked] = useState<string[]>([])

  useEffect(() => {
    if (endpointId == null) return
    let stale = false
    setModels(null)
    setError('')
    setPicked([])
    api<string[]>('GET', `/api/endpoints/${endpointId}/models`)
      .then((list) => !stale && setModels(list))
      .catch((e: Error) => {
        if (stale) return
        setModels([])
        setError(e.message)
      })
    return () => {
      stale = true
    }
  }, [endpointId])

  const toggle = (model: string) => setPicked((prev) => (prev.includes(model) ? prev.filter((m) => m !== model) : [...prev, model]))

  // A name the endpoint did not list (or could not list) can still be added by typing it.
  const typed = search.trim()
  const custom = [...picked.filter((m) => !models?.includes(m)), ...(typed && !models?.includes(typed) && !picked.includes(typed) ? [typed] : [])]

  return (
    <ModelSelector open onOpenChange={(open) => !open && props.onClose()}>
      <ModelSelectorContent title="新增模型" className="sm:max-w-lg">
        <div className="flex flex-col gap-2 border-b p-3">
          <div className="text-sm font-medium">新增模型</div>
          {endpoints.length === 0 ? (
            <div className="flex flex-col items-start gap-2 text-sm text-muted-foreground">
              還沒有可用的端點。請先新增一個 LLM server 端點。
              <Button size="sm" onClick={props.onOpenSettings}>
                前往設定
              </Button>
            </div>
          ) : (
            <Select value={endpointId == null ? undefined : String(endpointId)} onValueChange={(v) => setEndpointId(Number(v))}>
              <SelectTrigger className="w-full" aria-label="端點">
                <SelectValue placeholder="選擇端點" />
              </SelectTrigger>
              <SelectContent>
                {endpoints.map((ep) => (
                  <SelectItem key={ep.id} value={String(ep.id)}>
                    {ep.name}
                    <span className="text-muted-foreground">{ep.base_url}</span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
        </div>
        {endpoints.length > 0 && (
          <>
            <ModelSelectorInput placeholder="搜尋，或輸入模型名稱…" value={search} onValueChange={setSearch} />
            <ModelSelectorList>
              {models === null ? (
                <div className="flex items-center gap-2 p-4 text-sm text-muted-foreground">
                  <Spinner /> 正在讀取模型清單…
                </div>
              ) : (
                <>
                  {error && <div className="px-3 pt-3 text-sm text-destructive">讀取模型清單失敗：{error}。你仍可直接輸入模型名稱。</div>}
                  <ModelSelectorEmpty>沒有符合的模型</ModelSelectorEmpty>
                  {models.length > 0 && (
                    <ModelSelectorGroup heading="端點提供的模型">
                      {models.map((m) => (
                        <ModelSelectorItem key={m} value={m} onSelect={() => toggle(m)}>
                          <CheckIcon className={picked.includes(m) ? '' : 'invisible'} />
                          <ModelSelectorName>{m}</ModelSelectorName>
                        </ModelSelectorItem>
                      ))}
                    </ModelSelectorGroup>
                  )}
                  {custom.length > 0 && (
                    <ModelSelectorGroup heading="手動輸入">
                      {custom.map((m) => (
                        <ModelSelectorItem
                          key={m}
                          value={m}
                          onSelect={() => {
                            toggle(m)
                            setSearch('')
                          }}
                        >
                          {picked.includes(m) ? <CheckIcon /> : <PlusIcon />}
                          <ModelSelectorName>{picked.includes(m) ? m : `使用「${m}」`}</ModelSelectorName>
                        </ModelSelectorItem>
                      ))}
                    </ModelSelectorGroup>
                  )}
                </>
              )}
            </ModelSelectorList>
            <div className="flex items-center justify-end gap-2 border-t p-3">
              <Button variant="outline" onClick={props.onClose}>
                取消
              </Button>
              <Button disabled={endpointId == null || picked.length === 0} onClick={() => endpointId != null && props.onPick(endpointId, picked)}>
                加入{picked.length > 0 ? ` ${picked.length} 個模型` : ''}
              </Button>
            </div>
          </>
        )}
      </ModelSelectorContent>
    </ModelSelector>
  )
}
