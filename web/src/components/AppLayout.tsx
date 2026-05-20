import { Outlet } from 'react-router-dom'
import { AppSidebar } from '@/components/AppSidebar'

/** AppLayout is the shell for authenticated pages: a left sidebar plus the
 *  scrollable page content on the right. */
export function AppLayout() {
  return (
    <div className="flex h-screen overflow-hidden">
      <AppSidebar />
      <main className="flex-1 overflow-y-auto">
        <Outlet />
      </main>
    </div>
  )
}
