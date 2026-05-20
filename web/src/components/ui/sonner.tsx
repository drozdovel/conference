import { Toaster as SonnerToaster } from 'sonner'

export function Toaster() {
  return (
    <SonnerToaster
      theme="dark"
      position="top-center"
      richColors
      toastOptions={{
        classNames: {
          toast: 'border border-border bg-card text-card-foreground',
        },
      }}
    />
  )
}
