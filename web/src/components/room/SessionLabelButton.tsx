import { useState } from 'react'
import { Tag as TagIcon } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { MeetingSession } from '@/lib/types'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/spinner'
import { SessionLabelEditor } from '@/components/session/SessionLabelEditor'

interface Props {
  hostToken: string
}

/** SessionLabelButton lets a room host name and tag the meeting in progress
 *  without leaving the call. The label is loaded lazily when the dialog opens. */
export function SessionLabelButton({ hostToken }: Props) {
  const [open, setOpen] = useState(false)
  const [session, setSession] = useState<MeetingSession | null>(null)
  const [loading, setLoading] = useState(false)

  async function openDialog() {
    setOpen(true)
    setLoading(true)
    try {
      setSession(await api.host.getSession(hostToken))
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось загрузить встречу')
      setOpen(false)
    } finally {
      setLoading(false)
    }
  }

  async function save(input: { name: string; tags: string[] }) {
    try {
      setSession(await api.host.updateSession(hostToken, input))
      toast.success('Встреча помечена')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось сохранить метку')
    }
  }

  return (
    <>
      <Button variant="outline" size="sm" onClick={openDialog}>
        <TagIcon className="h-3.5 w-3.5" />
        Пометить
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Пометить встречу</DialogTitle>
            <DialogDescription>
              Название и теги помогут найти эту встречу позже.
            </DialogDescription>
          </DialogHeader>
          {loading || !session ? (
            <div className="flex justify-center py-6">
              <Spinner />
            </div>
          ) : (
            <SessionLabelEditor name={session.name} tags={session.tags} onSave={save} />
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}
