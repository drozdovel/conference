import { Navigate, Outlet } from 'react-router-dom'
import { useSession } from '@/lib/session'
import { PageSpinner } from '@/components/ui/spinner'

/** RequireAuth gates nested routes behind an authenticated session. */
export function RequireAuth() {
  const { status } = useSession()

  if (status === 'loading') {
    return <PageSpinner label="Загрузка…" />
  }
  if (status === 'anon') {
    return <Navigate to="/login" replace />
  }
  return <Outlet />
}
