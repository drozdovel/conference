import { useCallback, useEffect, useState } from 'react'
import { useParams } from 'react-router-dom'
import { api, ApiError } from '@/lib/api'
import type { JoinResponse, PublicRoom } from '@/lib/types'
import { PageSpinner } from '@/components/ui/spinner'
import { PreJoin, type JoinOptions } from '@/components/room/PreJoin'
import { Conference } from '@/components/room/Conference'
import { RoomMessage } from '@/components/room/RoomMessage'
import { LobbyWaiting } from '@/components/room/LobbyWaiting'

interface ActiveSession {
  join: JoinResponse
  options: JoinOptions
}

/** Waiting holds a guest's lobby request alongside the media choices they made,
 *  so the call starts with those settings once they are admitted. */
interface Waiting {
  requestId: string
  options: JoinOptions
}

export function RoomPage() {
  const { slug = '' } = useParams()

  const [room, setRoom] = useState<PublicRoom | null>(null)
  const [session, setSession] = useState<ActiveSession | null>(null)
  const [waiting, setWaiting] = useState<Waiting | null>(null)
  const [loadError, setLoadError] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    api
      .publicRoom(slug)
      .then((r) => !cancelled && setRoom(r))
      .catch((err) => {
        if (cancelled) return
        const notFound = err instanceof ApiError && err.status === 404
        setLoadError(
          notFound
            ? 'Такой комнаты не существует или она была архивирована.'
            : 'Не удалось загрузить комнату.',
        )
      })
    return () => {
      cancelled = true
    }
  }, [slug])

  // join requests a token through the single room link: the correct password
  // admits a host straight away, while a guest is admitted at once or instead
  // parked in the waiting room.
  const join = useCallback(
    async (name: string, options: JoinOptions, password: string) => {
      const result = await api.join(slug, name, password)
      if (result.status === 'admitted') {
        setSession({ join: result.join, options })
      } else {
        setWaiting({ requestId: result.requestId, options })
      }
    },
    [slug],
  )

  const admitted = useCallback(
    (token: JoinResponse) => {
      setSession({ join: token, options: waiting?.options ?? { camera: true, microphone: true } })
      setWaiting(null)
    },
    [waiting],
  )

  const leave = useCallback(() => setSession(null), [])
  const dismissWaiting = useCallback(() => setWaiting(null), [])

  if (loadError) {
    return (
      <RoomMessage
        title="Комната недоступна"
        body={loadError}
        action={{ label: 'Назад', to: '/rooms' }}
      />
    )
  }
  if (!room) {
    return <PageSpinner label="Загрузка комнаты…" />
  }
  if (session) {
    return <Conference session={session.join} options={session.options} onLeave={leave} />
  }
  if (waiting) {
    return (
      <LobbyWaiting
        slug={slug}
        requestId={waiting.requestId}
        roomName={room.name}
        onAdmitted={admitted}
        onDismiss={dismissWaiting}
      />
    )
  }
  return <PreJoin room={room} onJoin={join} />
}
