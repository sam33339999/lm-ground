import { CodeIcon, WorkflowIcon } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import type { CustomRendererProps } from 'streamdown'

import { CodeBlock, CodeBlockActions, CodeBlockContent, CodeBlockHeader, CodeBlockTitle } from '@/components/ui/code-block'
import { CopyButton, IconButton } from '@/lib/app'

// Pele draws with CSS variables, so pointing them at the theme tokens makes diagrams follow light/dark without a re-render.
const peleTheme = {
  '--pele-bg': 'transparent',
  '--pele-fg': 'var(--foreground)',
  '--pele-muted': 'var(--muted-foreground)',
  '--pele-line': 'var(--muted-foreground)',
  '--pele-surface': 'var(--muted)',
  '--pele-surface-alt': 'var(--accent)',
  '--pele-border': 'var(--border)',
  '--pele-accent': 'var(--chart-1)',
  '--pele-error': 'var(--destructive)',
} as React.CSSProperties

/** A ```mermaid fence rendered as a diagram by Pele; shows the source while streaming, on request, or when it fails to parse. */
export function MermaidDiagram({ code, isIncomplete }: CustomRendererProps) {
  const host = useRef<HTMLDivElement>(null)
  const [error, setError] = useState('')
  const [showSource, setShowSource] = useState(false)
  const source = code.trim()
  const drawn = !isIncomplete && !error && !showSource

  useEffect(() => {
    setError('')
  }, [source])

  useEffect(() => {
    const el = host.current
    if (!drawn || !el) return
    let cancelled = false
    let mounted: { destroy(): void } | undefined
    const fail = (e: unknown) => {
      if (!cancelled) setError(e instanceof Error ? e.message : String(e))
    }
    // pele/lazy loads only the diagram type this block uses.
    import('pele/lazy')
      .then(({ mountAsync }) => mountAsync(el, source, {
          zoom: 'auto',
          // Diagram text is model output: only web links, and never navigate this app away.
          linkSchemes: ['http', 'https'],
          linkRel: 'noopener noreferrer',
          onRender: () => queueMicrotask(() => el.querySelectorAll('a').forEach((a) => a.setAttribute('target', '_blank'))),
          onError: fail,
        }))
      .then((m) => {
        if (cancelled) m.destroy()
        else mounted = m
      })
      .catch(fail)
    return () => {
      cancelled = true
      mounted?.destroy()
      el.replaceChildren()
    }
  }, [drawn, source])

  return (
    <CodeBlock className="my-4">
      <CodeBlockHeader>
        <CodeBlockTitle>mermaid</CodeBlockTitle>
        <CodeBlockActions>
          {!isIncomplete && !error && (
            <IconButton label={showSource ? '顯示圖表' : '顯示原始碼'} size="icon-xs" onClick={() => setShowSource((v) => !v)}>
              {showSource ? <WorkflowIcon /> : <CodeIcon />}
            </IconButton>
          )}
          <CopyButton value={source} size="icon-xs" />
        </CodeBlockActions>
      </CodeBlockHeader>
      {drawn ? (
        <div ref={host} style={peleTheme} className="overflow-x-auto rounded-md bg-background p-3 [&_svg]:mx-auto [&_svg]:max-w-full" />
      ) : (
        <>
          {error && <p className="px-3 pt-1 pb-2 text-xs break-words text-destructive">圖表無法繪製：{error}</p>}
          <CodeBlockContent wrap className="max-h-80 overflow-y-auto">
            {source}
          </CodeBlockContent>
        </>
      )}
    </CodeBlock>
  )
}
