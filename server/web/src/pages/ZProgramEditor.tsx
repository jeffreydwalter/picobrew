import { ActionsMenu } from '../components/ActionsMenu'
import { useEffect, useRef, useState } from 'react'
import { useAuthoringDraft } from '../components/AuthoringDraft'
import { deleteAuthoringDrafts } from '../lib/authoringDrafts'
import { isZProgramRecipe, programRecord } from '../lib/programDraft'
import { Download, Save, Send, Trash2, Upload } from 'lucide-react'
import { useHub } from '../context'
import { api, download, errorMessage } from '../lib/api'
import { slug } from '../lib/utils'
import { recipeSavePath } from '../lib/programs'
import { ZProgramFields, isZProgramText, type ZProgramText } from '../components/ZProgramFields'
import type { Recipe, ZProgram } from '../types'
import { Button, Confirm, ErrorBanner, PageTitle } from '../components/ui'
import { TransferDialog } from '../components/TransferDialog'

export default function ZProgramEditor({
  initial,
  onImport,
  draftRecord,
  blank = true,
}: {
  initial: Recipe
  onImport: () => void
  draftRecord?: string
  blank?: boolean
}) {
  const hub = useHub()
  const form = useRef<HTMLFormElement>(null)
  const [saved, setSaved] = useState(initial)
  const [recipe, setRecipe] = useState(initial)
  const program = recipe.native_program!.z_program!
  const [inputText, setInputText] = useState<ZProgramText>([])
  const [dirty, setDirty] = useState(!initial.id && !blank)
  const mounted = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [send, setSend] = useState(false)
  const [remove, setRemove] = useState(false)
  const target = {
    scope: 'z-program',
    record: programRecord(initial, draftRecord),
    demo: hub.session.demo,
  }
  const draft = useAuthoringDraft({
    ...target,
    revision: saved.revision,
    dirty,
    value: { recipe, inputText },
    validate: (value: unknown) =>
      !!value &&
      typeof value === 'object' &&
      'recipe' in value &&
      isZProgramRecipe(value.recipe) &&
      'inputText' in value &&
      isZProgramText(value.inputText),
    restore: (value) => {
      setRecipe({ ...value.recipe, id: saved.id, revision: saved.revision })
      setInputText(value.inputText)
      setDirty(true)
    },
    discard: () => {
      setRecipe(saved)
      setInputText([])
      setError('')
      setDirty(false)
    },
  })
  function update(next: ZProgram) {
    setRecipe((current) => ({
      ...current,
      name: next.Name,
      native_program: { ...current.native_program!, name: next.Name, z_program: next },
    }))
    setDirty(true)
    setError('')
  }
  async function save() {
    setBusy(true)
    setError('')
    try {
      const body: Recipe = {
        ...recipe,
        name: program.Name,
        native_program: {
          id: recipe.native_program?.id || slug(program.Name).slice(0, 20),
          name: program.Name,
          steps: [],
          z_program: program,
        },
      }
      const result = await api<Recipe>(recipeSavePath(saved.id, 'z'), {
        method: saved.id ? 'PUT' : 'POST',
        body,
      })
      draft.clear()
      setSaved(result)
      setRecipe(result)
      setInputText([])
      setDirty(false)
      await hub.refresh()
      hub.notify('Z program saved.')
      if (!saved.id && mounted.current) hub.navigate('/recipes/' + result.id)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <PageTitle
        title={saved.id ? saved.name : 'Create a Z program'}
        eyebrow="Z Program Maker"
        back={() => hub.navigate('/recipes')}
        actions={
          <ActionsMenu
            items={[
              {
                label: 'Save program',
                icon: <Save size={16} />,
                disabled: busy,
                onSelect: () => form.current?.requestSubmit(),
              },
              {
                label: 'Send',
                icon: <Send size={16} />,
                disabled: busy || dirty || !saved.id,
                onSelect: () => setSend(true),
              },
            ]}
          />
        }
      />
      {draft.notice && (
        <fieldset className="program-fieldset" aria-label="Local draft" disabled={busy}>
          {draft.notice}
        </fieldset>
      )}
      <ErrorBanner message={error} />
      <form
        id="z-program"
        ref={form}
        className="editor-main"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <button type="submit" hidden disabled={busy} />
        <fieldset className="program-fieldset" disabled={busy}>
          <ZProgramFields
            program={program}
            update={update}
            inputText={inputText}
            onInputTextChange={(text) => {
              setInputText(text)
              setDirty(true)
            }}
            confirmSample={dirty || !!saved.id}
          />
        </fieldset>
      </form>
      <div className="inline-actions">
        <Button variant="secondary" disabled={busy} onClick={onImport}>
          <Upload size={16} />
          Import program
        </Button>
        <Button
          variant="secondary"
          disabled={busy || dirty || !saved.id}
          onClick={() =>
            download(
              '/recipes/' + saved.id + '/export?format=z-program',
              slug(saved.name) + '.json'
            ).catch((e) => setError(errorMessage(e)))
          }
        >
          <Download size={16} />
          Export Z program
        </Button>
        {saved.id && (
          <Button
            variant="secondary"
            disabled={dirty || busy}
            onClick={() =>
              download(
                '/recipes/' + saved.id + '/export?format=json',
                slug(saved.name) + '-hub.json'
              ).catch((e) => setError(errorMessage(e)))
            }
          >
            <Download size={16} />
            Export Hub JSON
          </Button>
        )}
        {saved.id && (
          <Button variant="ghost" disabled={busy} onClick={() => setRemove(true)}>
            <Trash2 size={16} />
            Delete program
          </Button>
        )}
      </div>
      {send && (
        <TransferDialog
          recipes={[saved]}
          initialSelection={[saved.id]}
          onClose={() => setSend(false)}
        />
      )}
      {remove && (
        <Confirm
          title="Delete this library program?"
          description={saved.name}
          label="Delete program"
          danger
          busy={busy}
          onClose={() => setRemove(false)}
          onConfirm={async () => {
            setBusy(true)
            try {
              await api('/recipes/' + saved.id, { method: 'DELETE' })
              deleteAuthoringDrafts(target)
              setDirty(false)
              await hub.refresh()
              if (mounted.current) hub.navigate('/recipes')
            } catch (e) {
              setError(errorMessage(e))
              setRemove(false)
            } finally {
              setBusy(false)
            }
          }}
        />
      )}
    </>
  )
}
