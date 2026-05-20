import { useEffect, useRef, useState } from 'react'
import { Mic, MicOff, Video, VideoOff } from 'lucide-react'
import type { PublicRoom } from '@/lib/types'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { PasswordInput } from '@/components/ui/password-input'
import { Spinner } from '@/components/ui/spinner'

const NAME_KEY = 'conference.display.name'

export interface JoinOptions {
  camera: boolean
  microphone: boolean
}

interface Props {
  room: PublicRoom
  onJoin: (name: string, options: JoinOptions, password: string) => Promise<void>
}

export function PreJoin({ room, onJoin }: Props) {
  const videoRef = useRef<HTMLVideoElement>(null)
  const streamRef = useRef<MediaStream | null>(null)
  const [name, setName] = useState(() => localStorage.getItem(NAME_KEY) ?? '')
  const [password, setPassword] = useState('')
  const [camera, setCamera] = useState(true)
  const [microphone, setMicrophone] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  // The single room link takes an optional password: the correct one admits
  // the joiner straight away as a host, a blank one makes them a guest. The
  // field only appears when the room actually has a password set.
  const showPassword = room.requiresPassword

  // joinLabel reflects what submitting will actually do.
  function joinLabel(): string {
    if (room.requiresPassword && password.trim()) return 'Войти как ведущий'
    return room.waitingRoom ? 'Запросить вход' : 'Войти в комнату'
  }

  // Maintain a local preview stream that mirrors the camera/mic toggles.
  useEffect(() => {
    let cancelled = false
    if (!camera && !microphone) {
      stopStream()
      return
    }
    navigator.mediaDevices
      .getUserMedia({ video: camera, audio: microphone })
      .then((stream) => {
        if (cancelled) {
          stream.getTracks().forEach((t) => t.stop())
          return
        }
        stopStream()
        streamRef.current = stream
        if (videoRef.current) videoRef.current.srcObject = stream
      })
      .catch(() => {
        /* device unavailable or denied — joining still works without it */
      })
    return () => {
      cancelled = true
    }
  }, [camera, microphone])

  useEffect(() => stopStream, [])

  function stopStream() {
    streamRef.current?.getTracks().forEach((t) => t.stop())
    streamRef.current = null
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    const trimmed = name.trim()
    if (!trimmed || busy) return
    setBusy(true)
    setError(null)
    localStorage.setItem(NAME_KEY, trimmed)
    try {
      await onJoin(trimmed, { camera, microphone }, password)
      stopStream()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Не удалось войти в комнату')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center px-6 py-10">
      <Card className="w-full max-w-md">
        <CardHeader>
          <CardTitle>{room.name}</CardTitle>
          <CardDescription>
            {room.description || 'Введите ваше имя, чтобы войти.'}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <div className="mb-4 aspect-video overflow-hidden rounded-lg border border-border bg-secondary">
            {camera ? (
              <video
                ref={videoRef}
                autoPlay
                muted
                playsInline
                className="h-full w-full scale-x-[-1] object-cover"
              />
            ) : (
              <div className="flex h-full items-center justify-center text-sm text-muted-foreground">
                Камера выключена
              </div>
            )}
          </div>

          <div className="mb-4 flex justify-center gap-2">
            <Button
              type="button"
              variant={camera ? 'secondary' : 'outline'}
              size="icon"
              onClick={() => setCamera((v) => !v)}
              title={camera ? 'Выключить камеру' : 'Включить камеру'}
            >
              {camera ? <Video className="h-4 w-4" /> : <VideoOff className="h-4 w-4" />}
            </Button>
            <Button
              type="button"
              variant={microphone ? 'secondary' : 'outline'}
              size="icon"
              onClick={() => setMicrophone((v) => !v)}
              title={microphone ? 'Выключить микрофон' : 'Включить микрофон'}
            >
              {microphone ? <Mic className="h-4 w-4" /> : <MicOff className="h-4 w-4" />}
            </Button>
          </div>

          <form className="flex flex-col gap-4" onSubmit={submit}>
            <div className="flex flex-col gap-2">
              <Label htmlFor="display-name">Ваше имя</Label>
              <Input
                id="display-name"
                autoFocus
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="Jane Doe"
                maxLength={80}
              />
            </div>
            {showPassword ? (
              <div className="flex flex-col gap-2">
                <Label htmlFor="room-password">Пароль комнаты</Label>
                <PasswordInput
                  id="room-password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder="Оставьте пустым, чтобы войти гостем"
                  autoComplete="off"
                />
                <p className="text-xs text-muted-foreground">
                  Введите пароль, чтобы войти как ведущий.{' '}
                  {room.waitingRoom
                    ? 'Оставьте поле пустым, чтобы подождать в зале ожидания, пока ведущий вас впустит.'
                    : 'Оставьте поле пустым, чтобы войти гостем.'}
                </p>
              </div>
            ) : null}
            {error ? <p className="text-sm text-destructive">{error}</p> : null}
            <Button
              type="submit"
              size="lg"
              disabled={busy || !name.trim()}
              className={cn(busy && 'opacity-80')}
            >
              {busy ? <Spinner /> : null}
              {joinLabel()}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  )
}
