import { cn } from '@/lib/utils'

/**
 * The lm-ground mark: several models standing side by side on common ground, one of them ahead.
 * Colours come from the theme, so it follows light and dark mode. public/favicon.svg is the same drawing.
 */
export function Logo({ className, ...props }: React.ComponentProps<'svg'>) {
  return (
    <svg viewBox="0 0 32 32" role="img" aria-label="lm-ground" className={cn('size-8 shrink-0 text-primary', className)} {...props}>
      <rect width="32" height="32" rx="8" fill="currentColor" />
      <rect x="7.5" y="13" width="4.5" height="9" rx="2.25" className="fill-primary-foreground" />
      <rect x="13.75" y="7" width="4.5" height="15" rx="2.25" className="fill-chart-1" />
      <rect x="20" y="10.5" width="4.5" height="11.5" rx="2.25" className="fill-primary-foreground" />
      <rect x="6" y="24" width="20" height="2" rx="1" className="fill-primary-foreground" opacity=".55" />
    </svg>
  )
}
