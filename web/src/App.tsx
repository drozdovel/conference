import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { Toaster } from '@/components/ui/sonner'
import { SessionProvider } from '@/lib/session'
import { AppLayout } from '@/components/AppLayout'
import { RequireAuth } from '@/components/RequireAuth'
import { LoginPage } from '@/pages/LoginPage'
import { RegisterPage } from '@/pages/RegisterPage'
import { RoomsListPage } from '@/pages/RoomsListPage'
import { RoomDetailPage } from '@/pages/RoomDetailPage'
import { SessionPage } from '@/pages/SessionPage'
import { CabinetPage } from '@/pages/CabinetPage'
import { RoomPage } from '@/pages/RoomPage'
import { NotFoundPage } from '@/pages/NotFoundPage'

export default function App() {
  return (
    <SessionProvider>
      <BrowserRouter>
        <Routes>
          {/* Public auth pages. */}
          <Route path="/login" element={<LoginPage />} />
          <Route path="/register" element={<RegisterPage />} />

          {/* Authenticated workspace. */}
          <Route element={<RequireAuth />}>
            <Route element={<AppLayout />}>
              <Route path="/" element={<Navigate to="/rooms" replace />} />
              <Route path="/rooms" element={<RoomsListPage />} />
              <Route path="/rooms/:roomId" element={<RoomDetailPage />} />
              <Route
                path="/rooms/:roomId/sessions/:sessionId"
                element={<SessionPage />}
              />
              <Route path="/settings" element={<CabinetPage />} />
            </Route>
          </Route>

          {/* Public room join. */}
          <Route path="/r/:slug" element={<RoomPage />} />
          <Route path="*" element={<NotFoundPage />} />
        </Routes>
        <Toaster />
      </BrowserRouter>
    </SessionProvider>
  )
}
