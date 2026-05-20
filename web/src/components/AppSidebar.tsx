import type { ComponentType } from 'react'
import { Link, NavLink, useNavigate } from 'react-router-dom'
import { LogOut, Settings, Video } from 'lucide-react'
import { useSession } from '@/lib/session'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'

interface NavItem {
  to: string
  label: string
  icon: ComponentType<{ className?: string }>
}

const NAV_ITEMS: NavItem[] = [
  { to: '/rooms', label: 'Rooms', icon: Video },
  { to: '/settings', label: 'Settings', icon: Settings },
]

/** AppSidebar is the persistent left navigation for authenticated pages. */
export function AppSidebar() {
  const navigate = useNavigate()
  const { account, signOut } = useSession()

  function onSignOut() {
    signOut()
    navigate('/login', { replace: true })
  }

  return (
    <aside className="flex w-60 shrink-0 flex-col border-r border-border bg-sidebar">
      <Link
        to="/rooms"
        className="flex h-14 items-center gap-2 border-b border-border px-5 font-semibold tracking-tight"
      >
        <Video className="h-5 w-5 text-primary" />
        Conference
      </Link>

      <nav className="flex flex-1 flex-col gap-1 p-3">
        {NAV_ITEMS.map((item) => (
          <NavLink
            key={item.to}
            to={item.to}
            className={({ isActive }) =>
              cn(
                'flex items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium transition-colors',
                isActive
                  ? 'bg-secondary text-foreground'
                  : 'text-muted-foreground hover:bg-secondary/50 hover:text-foreground',
              )
            }
          >
            <item.icon className="h-4 w-4" />
            {item.label}
          </NavLink>
        ))}
      </nav>

      <div className="border-t border-border p-3">
        <div className="flex items-center gap-2">
          {account ? (
            <div className="min-w-0 flex-1 leading-tight">
              <p className="truncate text-sm font-medium">{account.user.name}</p>
              <p className="truncate text-xs text-muted-foreground">{account.company.name}</p>
            </div>
          ) : (
            <div className="flex-1" />
          )}
          <Button variant="ghost" size="icon" onClick={onSignOut} title="Sign out">
            <LogOut className="h-4 w-4" />
          </Button>
        </div>
      </div>
    </aside>
  )
}
