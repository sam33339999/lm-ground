import { Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectTrigger, SelectValue } from '@/components/ui/select'

import type { Soul } from '@/api'

const NONE = 'none'
const CUSTOM = 'custom'

/**
 * Picks a persona for a conversation. A soul is just a saved system prompt, so the current choice is
 * whichever soul's prompt equals the conversation's system prompt; a prompt that matches none is "自訂".
 */
export function SoulSelect(props: {
  id?: string
  souls: Soul[]
  systemPrompt: string
  disabled?: boolean
  onChange: (systemPrompt: string) => void
  className?: string
}) {
  const { souls, systemPrompt } = props
  const current = souls.find((s) => s.prompt === systemPrompt)
  const value = current ? String(current.id) : systemPrompt.trim() === '' ? NONE : CUSTOM

  return (
    <Select
      value={value}
      disabled={props.disabled}
      onValueChange={(v) => {
        if (v === NONE) props.onChange('')
        else if (v !== CUSTOM) props.onChange(souls.find((s) => String(s.id) === v)?.prompt ?? systemPrompt)
      }}
    >
      <SelectTrigger id={props.id} className={props.className} aria-label="人設">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={NONE}>不使用人設</SelectItem>
        {value === CUSTOM && <SelectItem value={CUSTOM}>自訂 system prompt</SelectItem>}
        {souls.length > 0 && (
          <SelectGroup>
            <SelectLabel>人設</SelectLabel>
            {souls.map((s) => (
              <SelectItem key={s.id} value={String(s.id)}>
                {s.name}
              </SelectItem>
            ))}
          </SelectGroup>
        )}
      </SelectContent>
    </Select>
  )
}
