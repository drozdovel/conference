import { useEffect, useState } from 'react'
import { Tag as TagIcon, X } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

const MAX_NAME_LEN = 120
const MAX_TAG_LEN = 40
const MAX_TAGS = 20

interface LabelInput {
  name: string
  tags: string[]
}

interface Props {
  name: string
  tags: string[]
  /** onSave persists the label; it is responsible for surfacing any error. */
  onSave: (input: LabelInput) => Promise<void>
  /** namePlaceholder is shown when the name field is empty. */
  namePlaceholder?: string
}

/** sameTags compares two tag lists order-sensitively. */
function sameTags(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((tag, i) => tag === b[i])
}

/** SessionLabelEditor edits a meeting's name and tags. It is reused on the
 *  session review page and inside the live room, so it owns only its draft
 *  state and defers persistence to onSave. */
export function SessionLabelEditor({ name, tags, onSave, namePlaceholder }: Props) {
  const [draftName, setDraftName] = useState(name)
  const [draftTags, setDraftTags] = useState<string[]>(tags)
  const [tagInput, setTagInput] = useState('')
  const [saving, setSaving] = useState(false)

  // Re-sync the draft when the persisted label changes under us — a reload, or
  // this editor's own successful save flowing back through props.
  useEffect(() => {
    setDraftName(name)
    setDraftTags(tags)
  }, [name, tags])

  const dirty = draftName.trim() !== name.trim() || !sameTags(draftTags, tags)

  function addTag() {
    const tag = tagInput.trim()
    setTagInput('')
    if (!tag || tag.length > MAX_TAG_LEN || draftTags.length >= MAX_TAGS) return
    if (draftTags.some((t) => t.toLowerCase() === tag.toLowerCase())) return
    setDraftTags((prev) => [...prev, tag])
  }

  function removeTag(tag: string) {
    setDraftTags((prev) => prev.filter((t) => t !== tag))
  }

  function onTagKeyDown(e: React.KeyboardEvent<HTMLInputElement>) {
    if (e.key === 'Enter' || e.key === ',') {
      e.preventDefault()
      addTag()
    } else if (e.key === 'Backspace' && tagInput === '' && draftTags.length > 0) {
      removeTag(draftTags[draftTags.length - 1])
    }
  }

  async function save() {
    if (!dirty || saving) return
    setSaving(true)
    try {
      await onSave({ name: draftName.trim(), tags: draftTags })
    } catch {
      // onSave surfaces its own error; keep the draft so the user can retry.
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-col gap-1.5">
        <Label className="text-xs text-muted-foreground">Название встречи</Label>
        <Input
          value={draftName}
          maxLength={MAX_NAME_LEN}
          placeholder={namePlaceholder ?? 'Без названия'}
          onChange={(e) => setDraftName(e.target.value)}
        />
      </div>

      <div className="flex flex-col gap-1.5">
        <Label className="text-xs text-muted-foreground">Теги</Label>
        {draftTags.length > 0 ? (
          <div className="flex flex-wrap gap-1.5">
            {draftTags.map((tag) => (
              <Badge key={tag} variant="outline" className="gap-1 pr-1">
                <TagIcon className="h-3 w-3" />
                {tag}
                <button
                  type="button"
                  onClick={() => removeTag(tag)}
                  className="rounded-full p-0.5 transition-colors hover:bg-secondary hover:text-foreground"
                >
                  <X className="h-3 w-3" />
                  <span className="sr-only">Удалить тег</span>
                </button>
              </Badge>
            ))}
          </div>
        ) : null}
        <Input
          value={tagInput}
          maxLength={MAX_TAG_LEN}
          placeholder="Добавить тег, нажать Enter"
          onChange={(e) => setTagInput(e.target.value)}
          onKeyDown={onTagKeyDown}
        />
      </div>

      <Button
        type="button"
        size="sm"
        onClick={save}
        disabled={!dirty || saving}
        className="self-start"
      >
        {saving ? 'Сохранение…' : 'Сохранить'}
      </Button>
    </div>
  )
}
