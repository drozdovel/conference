import { Link } from 'react-router-dom'
import { buttonVariants } from '@/components/ui/button'

/** RoomMessage is a centered full-screen notice used for room errors and exits. */
export function RoomMessage({
  title,
  body,
  action,
}: {
  title: string
  body: string
  action?: { label: string; to: string }
}) {
  return (
    <div className="flex min-h-screen flex-col items-center justify-center gap-3 px-6 text-center">
      <h1 className="text-xl font-semibold tracking-tight">{title}</h1>
      <p className="max-w-sm text-sm text-muted-foreground">{body}</p>
      {action ? (
        <Link to={action.to} className={buttonVariants({ variant: 'outline' })}>
          {action.label}
        </Link>
      ) : null}
    </div>
  )
}
