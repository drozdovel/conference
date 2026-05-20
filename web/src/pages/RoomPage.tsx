import { useCallback, useEffect, useState } from 'react'
import { useParams, useSearchParams } from 'react-router-dom'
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
  const [searchParams] = useSearchParams()
  const hostRoomId = searchParams.get('host')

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
          notFound ? 'This room does not exist or has been archived.' : 'Failed to load the room.',
        )
      })
    return () => {
      cancelled = true
    }
  }, [slug])

  // join requests a token: a host always gets one straight away, while a guest
  // may instead be parked in the waiting room.
  const join = useCallback(
    async (name: string, options: JoinOptions, password: string) => {
      if (hostRoomId) {
        const result = await api.hostToken(hostRoomId, name)
        setSession({ join: result, options })
        return
      }
      const result = await api.join(slug, name, password)
      if (result.status === 'admitted') {
        setSession({ join: result.join, options })
      } else {
        setWaiting({ requestId: result.requestId, options })
      }
    },
    [slug, hostRoomId],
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
        title="Room unavailable"
        body={loadError}
        action={{ label: 'Back', to: '/rooms' }}
      />
    )
  }
  if (!room) {
    return <PageSpinner label="Loading room…" />
  }
  if (session) {
    return (
      <Conference
        session={session.join}
        options={session.options}
        hostRoomId={hostRoomId}
        onLeave={leave}
      />
    )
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
  return <PreJoin room={room} intendsHost={hostRoomId !== null} onJoin={join} />
}
