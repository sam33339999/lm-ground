import { cjk } from '@streamdown/cjk'
import { code } from '@streamdown/code'
import { math } from '@streamdown/math'
import { CheckIcon, CopyIcon } from 'lucide-react'
import { createContext, memo, useCallback, useContext, useEffect, useState, type ComponentProps, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Streamdown } from 'streamdown'

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { HtmlPreview } from '@/components/html-preview'
import { MermaidDiagram } from '@/components/mermaid-diagram'
import { Button } from '@/components/ui/button'
import { CodeBlock, CodeBlockActions, CodeBlockContent, CodeBlockHeader, CodeBlockLine, CodeBlockTitle } from '@/components/ui/code-block'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { useHighlightedCode } from '@/hooks/use-highlighted-code'
import { cn } from '@/lib/utils'

// ---- notifications ----

export function notify(message: string) {
  toast(message)
}

/** Runs an async action and shows its error as a toast. Returns undefined on failure. */
export async function attempt<T>(action: () => Promise<T>): Promise<T | undefined> {
  try {
    return await action()
  } catch (e) {
    toast.error(e instanceof Error ? e.message : String(e))
    return undefined
  }
}

// ---- clipboard ----

/** navigator.clipboard needs a secure context, which a plain-HTTP LAN address is not; fall back to execCommand. */
export async function copyText(text: string): Promise<void> {
  if (navigator.clipboard && window.isSecureContext) {
    await navigator.clipboard.writeText(text)
    return
  }
  const ta = document.createElement('textarea')
  ta.value = text
  ta.style.position = 'fixed'
  ta.style.opacity = '0'
  document.body.appendChild(ta)
  ta.select()
  document.execCommand('copy')
  ta.remove()
}

/** Icon button with a tooltip; the label doubles as the accessible name. */
export function IconButton({ label, children, ...props }: ComponentProps<typeof Button> & { label: string }) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={label} {...props}>
          {children}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

export function CopyButton({ value, label = '複製', ...props }: ComponentProps<typeof Button> & { value: string; label?: string }) {
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), 2000)
    return () => clearTimeout(timer)
  }, [copied])
  return (
    <IconButton label={copied ? '已複製' : label} onClick={() => void copyText(value).then(() => setCopied(true))} {...props}>
      {copied ? <CheckIcon /> : <CopyIcon />}
    </IconButton>
  )
}

// ---- markdown ----

const streamdownPlugins = {
  cjk,
  code,
  math,
  renderers: [
    { language: 'mermaid', component: MermaidDiagram },
    { language: 'html', component: HtmlPreview },
  ],
}

/** Model output rendered as markdown; tolerates the half-finished markdown of a response that is still streaming. */
export const Response = memo(function Response({ text, streaming, className }: { text: string; streaming?: boolean; className?: string }) {
  return (
    <Streamdown
      plugins={streamdownPlugins}
      // Tells code-fence renderers (diagrams, HTML preview) to wait until the fence has closed.
      isAnimating={streaming}
      className={cn('min-w-0 text-sm [&>*:first-child]:mt-0 [&>*:last-child]:mb-0', className)}>
      {text}
    </Streamdown>
  )
})

// ---- code / raw text ----

/** A titled, copyable block of text; pass a language (e.g. "json") to get syntax highlighting. */
export function CodeView(props: { title: string; value: string; language?: string; className?: string }) {
  return (
    <CodeBlock>
      <CodeBlockHeader>
        <CodeBlockTitle>{props.title}</CodeBlockTitle>
        <CodeBlockActions>
          <CopyButton value={props.value} size="icon-xs" />
        </CodeBlockActions>
      </CodeBlockHeader>
      {props.language ? (
        <HighlightedContent value={props.value} language={props.language} className={props.className} />
      ) : (
        <CodeBlockContent wrap className={cn('max-h-80 overflow-y-auto', props.className)}>
          {props.value}
        </CodeBlockContent>
      )}
    </CodeBlock>
  )
}

function HighlightedContent({ value, language, className }: { value: string; language: string; className?: string }) {
  const lines = useHighlightedCode(value, language)
  return (
    <CodeBlockContent wrap className={cn('max-h-80 overflow-y-auto', className)}>
      {lines.map((line, i) => (
        <CodeBlockLine key={i}>{line}</CodeBlockLine>
      ))}
    </CodeBlockContent>
  )
}

// ---- confirmation dialog ----

interface ConfirmOptions {
  title: string
  description?: string
  action?: string
  destructive?: boolean
}

const ConfirmContext = createContext<(options: ConfirmOptions) => Promise<boolean>>(() => Promise.resolve(false))

/** `const confirm = useConfirm(); if (await confirm({ title: '…' })) …` */
export const useConfirm = () => useContext(ConfirmContext)

export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [pending, setPending] = useState<(ConfirmOptions & { resolve: (ok: boolean) => void }) | null>(null)
  const [open, setOpen] = useState(false)

  const confirm = useCallback(
    (options: ConfirmOptions) =>
      new Promise<boolean>((resolve) => {
        setPending({ ...options, resolve })
        setOpen(true)
      }),
    [],
  )
  const settle = (ok: boolean) => {
    pending?.resolve(ok) // resolving twice is harmless; the first answer wins
    setOpen(false)
  }

  return (
    <ConfirmContext value={confirm}>
      {children}
      <AlertDialog open={open} onOpenChange={(next) => !next && settle(false)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{pending?.title}</AlertDialogTitle>
            {pending?.description && <AlertDialogDescription>{pending.description}</AlertDialogDescription>}
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction variant={pending?.destructive ? 'destructive' : 'default'} onClick={() => settle(true)}>
              {pending?.action ?? '確定'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </ConfirmContext>
  )
}
