import { CodeIcon, DownloadIcon, EyeIcon, Maximize2Icon, PlayIcon } from 'lucide-react'
import { useState } from 'react'
import type { CustomRendererProps } from 'streamdown'

import { Button } from '@/components/ui/button'
import { CodeBlock, CodeBlockActions, CodeBlockContent, CodeBlockHeader, CodeBlockLine, CodeBlockTitle } from '@/components/ui/code-block'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { useHighlightedCode } from '@/hooks/use-highlighted-code'
import { useIsMobile } from '@/hooks/use-mobile'
import { CopyButton, IconButton } from '@/lib/app'
import { cn } from '@/lib/utils'

/**
 * The page a model wrote, running in a sandboxed frame. Without allow-same-origin the frame gets an
 * opaque origin: its scripts run, but cannot read this app's cookies or storage or call its API as the user.
 * The page is always given a white canvas, as generated HTML rarely styles for a dark host.
 */
function Frame({ html, className }: { html: string; className?: string }) {
  return (
    <iframe
      title="HTML 預覽"
      srcDoc={html}
      sandbox="allow-scripts"
      referrerPolicy="no-referrer"
      loading="lazy"
      className={cn('block w-full rounded-md border bg-white', className)}
    />
  )
}

function Source({ code }: { code: string }) {
  const lines = useHighlightedCode(code, 'html')
  return (
    <CodeBlockContent wrap className="max-h-96 overflow-y-auto">
      {lines.map((line, i) => (
        <CodeBlockLine key={i}>{line}</CodeBlockLine>
      ))}
    </CodeBlockContent>
  )
}

function download(html: string) {
  const url = URL.createObjectURL(new Blob([html], { type: 'text/html' }))
  const a = document.createElement('a')
  a.href = url
  a.download = 'preview.html'
  a.click()
  URL.revokeObjectURL(url)
}

/**
 * A ```html fence: source while it streams, then a live preview with a switch back to the source.
 * On a phone the page never runs inside the conversation: a frame there swallows the scroll gestures
 * and a heavy page freezes the whole chat. It runs only in a dialog the reader opens and closes.
 */
export function HtmlPreview({ code, isIncomplete }: CustomRendererProps) {
  const [view, setView] = useState<'preview' | 'source'>('preview')
  const [expanded, setExpanded] = useState(false)
  const isMobile = useIsMobile()
  const preview = !isIncomplete && view === 'preview'

  return (
    <CodeBlock className="my-4">
      <CodeBlockHeader>
        <CodeBlockTitle>html</CodeBlockTitle>
        <CodeBlockActions>
          {!isIncomplete && (
            <>
              <IconButton label={preview ? '顯示原始碼' : '顯示預覽'} size="icon-xs" onClick={() => setView(preview ? 'source' : 'preview')}>
                {preview ? <CodeIcon /> : <EyeIcon />}
              </IconButton>
              {!isMobile && (
                <IconButton label="放大預覽" size="icon-xs" onClick={() => setExpanded(true)}>
                  <Maximize2Icon />
                </IconButton>
              )}
              <IconButton label="下載 HTML 檔" size="icon-xs" onClick={() => download(code)}>
                <DownloadIcon />
              </IconButton>
            </>
          )}
          <CopyButton value={code} size="icon-xs" />
        </CodeBlockActions>
      </CodeBlockHeader>
      {/* resize-y lets the reader drag the frame taller without leaving the column. */}
      {!preview ? (
        <Source code={code} />
      ) : isMobile ? (
        <div className="p-3">
          <Button variant="outline" className="w-full" onClick={() => setExpanded(true)}>
            <PlayIcon /> 開啟預覽
          </Button>
        </div>
      ) : (
        <Frame html={code} className="h-96 resize-y" />
      )}
      {expanded && (
        <Dialog open onOpenChange={(open) => !open && setExpanded(false)}>
          <DialogContent className="flex h-[92dvh] flex-col sm:max-w-[min(96vw,100rem)]">
            <DialogHeader>
              <DialogTitle>HTML 預覽</DialogTitle>
              <DialogDescription>模型產生的頁面在隔離的框架中執行，無法存取你的登入狀態。</DialogDescription>
            </DialogHeader>
            <Frame html={code} className="min-h-0 flex-1" />
          </DialogContent>
        </Dialog>
      )}
    </CodeBlock>
  )
}
