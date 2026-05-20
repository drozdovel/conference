import type { ReactNode } from 'react'
import { Video } from 'lucide-react'

/** AuthShell centers an auth form on the page beneath the product mark. */
export function AuthShell({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-screen flex-col items-center justify-center gap-6 px-6 py-12">
      <div className="flex items-center gap-2 text-lg font-semibold tracking-tight">
        <Video className="h-6 w-6 text-primary" />
        Conference
      </div>
      {children}
    </div>
  )
}
