import { ExternalLinkIcon } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

/** An uploaded image enlarged in a dialog; the button beside the close button opens the original on its own page. */
export function ImageViewer({ id, onClose }: { id: string; onClose: () => void }) {
  const src = `/api/images/${id}`
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="flex max-h-[92vh] flex-col sm:max-w-[min(92vw,80rem)]">
        <DialogHeader>
          <DialogTitle>圖片</DialogTitle>
          <DialogDescription className="sr-only">放大檢視附加的圖片</DialogDescription>
        </DialogHeader>
        <Tooltip>
          <TooltipTrigger asChild>
            <Button asChild variant="ghost" size="icon-sm" className="absolute top-2 right-11">
              <a href={src} target="_blank" rel="noreferrer" aria-label="在新分頁開啟原圖">
                <ExternalLinkIcon />
              </a>
            </Button>
          </TooltipTrigger>
          <TooltipContent>在新分頁開啟原圖</TooltipContent>
        </Tooltip>
        <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto rounded-md bg-muted/40">
          <img src={src} alt="附加的圖片" className="max-h-[78vh] max-w-full object-contain" />
        </div>
      </DialogContent>
    </Dialog>
  )
}
