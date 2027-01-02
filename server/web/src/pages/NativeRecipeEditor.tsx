import { ActionsMenu } from '../components/ActionsMenu'
import { ConditioningFields } from '../components/FermentationPlan'
import { ArchivedIngredients } from '../components/ArchivedIngredients'
import { RecipeStyleField } from '../components/RecipeStyleField'
import { BeerCrafter } from '../components/BeerCrafter'
import { useEffect, useRef, useState } from 'react'
import { useAuthoringDraft } from '../components/AuthoringDraft'
import { deleteAuthoringDrafts } from '../lib/authoringDrafts'
import { isNativeDraft, programRecord } from '../lib/programDraft'
import { Copy, Download, History, Save, Send, Trash2 } from 'lucide-react'
import type { CatalogDetail, Recipe } from '../types'
import { useHub, useResource } from '../context'
import { api, download, errorMessage } from '../lib/api'
import { copyProgram, kindLabel, programTiming, recipeSavePath } from '../lib/programs'
import { dateLabel, modelLabel, slug } from '../lib/utils'
import {
  Button,
  Confirm,
  ErrorBanner,
  Field,
  Loading,
  Modal,
  PageTitle,
  SectionHeading,
} from '../components/ui'
import { ProgramFields, Provenance } from '../components/Program'
import { stockTarget } from '../components/StockZymaticTransfer'
import { TransferDialog } from '../components/TransferDialog'

export default function NativeRecipeEditor({
  initial,
  isNew,
  blank = false,
  draftRecord,
}: {
  initial: Recipe
  isNew: boolean
  blank?: boolean
  draftRecord?: string
}) {
  const hub = useHub()
  const [saved, setSaved] = useState<Recipe>(() => ({
    ...initial,
    tags: initial.tags || [],
    native_program: initial.native_program
      ? copyProgram(initial.native_program)
      : { id: '', name: initial.name, steps: [] },
  }))
  const [recipe, setRecipe] = useState(saved)
  const mounted = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])
  const [dirty, setDirty] = useState(isNew && !blank)
  const [tags, setTags] = useState((initial.tags || []).join(', '))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [transfer, setTransfer] = useState(false)
  const [revisions, setRevisions] = useState(false)
  const [remove, setRemove] = useState(false)
  const catalogID = recipe.provenance?.catalog_id
  const original = useResource<CatalogDetail>(
    catalogID ? '/catalog/' + encodeURIComponent(catalogID) : null
  )
  const targetModel =
    !recipe.provenance &&
    ['pico-s', 'pico-pro', 'pico-c', 'zymatic'].includes(recipe.source_model || '')
      ? recipe.source_model
      : undefined
  const program = recipe.native_program!
  const archived = original.data?.native_program
  const recoverKit =
    !program.z_pak &&
    !program.z_program &&
    !program.z_cloud &&
    recipe.source_model === 'pico' &&
    recipe.kind === 'native-program' &&
    archived?.z_pak &&
    original.data?.provenance.sha256 === recipe.provenance?.sha256 &&
    program.steps.length === archived.steps.length &&
    program.steps.every((s, i) => {
      const a = archived.steps[i]
      return (
        s.name === a.name &&
        s.location === a.location &&
        s.target_f === a.target_f &&
        s.minutes === a.minutes &&
        s.drain_minutes === a.drain_minutes
      )
    })
      ? archived.z_pak
      : undefined
  const target = {
    scope: 'native-program',
    record: programRecord(initial, draftRecord),
    demo: hub.session.demo,
  }
  const draft = useAuthoringDraft({
    ...target,
    revision: saved.revision,
    dirty,
    value: { recipe, tags },
    validate: isNativeDraft,
    restore: (value) => {
      setRecipe({ ...value.recipe, id: saved.id, revision: saved.revision })
      setTags(value.tags)
      setDirty(true)
    },
    discard: () => {
      setRecipe(saved)
      setTags((saved.tags || []).join(', '))
      setError('')
      setDirty(false)
    },
  })
  function update(patch: Partial<Recipe>) {
    setRecipe((value) => ({ ...value, ...patch }))
    setDirty(true)
  }
  async function save() {
    if (recipe.source_model === 'zymatic' && program.steps.at(-1)?.location === 6) {
      setError('Add a step after the pause or remove it.')
      return
    }
    setBusy(true)
    setError('')
    try {
      const saved = await api<Recipe>(recipeSavePath(isNew ? '' : recipe.id, targetModel), {
        method: isNew ? 'POST' : 'PUT',
        body: {
          ...recipe,
          native_program: {
            ...program,
            id: program.id || slug(recipe.name).slice(0, 20),
            name: recipe.name,
          },
          tags: tags
            .split(',')
            .map((tag) => tag.trim())
            .filter(Boolean),
        },
      })
      draft.clear()
      setSaved(saved)
      setRecipe(saved)
      setTags((saved.tags || []).join(', '))
      setDirty(false)
      await hub.refresh()
      hub.notify(`${kindLabel(saved.kind, saved.source_model)} saved to your library.`)
      if (isNew && mounted.current) hub.navigate(`/recipes/${saved.id}`)
    } catch (error) {
      setError(errorMessage(error))
    } finally {
      setBusy(false)
    }
  }
  const saveAction = {
    label: busy ? 'Saving…' : 'Save program',
    disabled: busy,
    onSelect: () => void save(),
    icon: <Save size={16} />,
  }
  return (
    <>
      <PageTitle
        back={() => hub.navigate('/recipes')}
        eyebrow={`${kindLabel(recipe.kind, recipe.source_model).toUpperCase()} · ${isNew ? 'NEW PROGRAM' : `REVISION ${recipe.revision}`}${dirty ? ' · UNSAVED CHANGES' : ''}`}
        title={recipe.name || 'Untitled program'}
        description="Preview a transfer to check the brewer’s firmware and available recipe slots."
        actions={
          isNew ? (
            <Button disabled={saveAction.disabled} onClick={saveAction.onSelect}>
              {saveAction.icon}
              {saveAction.label}
            </Button>
          ) : (
            <ActionsMenu
              items={[
                saveAction,
                {
                  label: 'Send',
                  icon: <Send size={16} />,
                  disabled: dirty || busy,
                  onSelect: () => setTransfer(true),
                },
              ]}
            />
          )
        }
      />
      {draft.notice && (
        <fieldset className="program-fieldset" aria-label="Local draft" disabled={busy}>
          {draft.notice}
        </fieldset>
      )}
      <ErrorBanner message={error} />
      <dl className="program-overview" aria-label="Program summary">
        <div>
          <dt>Source machine</dt>
          <dd>{modelLabel(recipe.source_model)}</dd>
        </div>
        <div>
          <dt>Steps</dt>
          <dd>{program.steps.length}</dd>
        </div>
        <div>
          <dt>Schedule</dt>
          <dd>{programTiming(program, recipe.source_model)}</dd>
        </div>
      </dl>
      <fieldset className="program-fieldset" disabled={busy}>
        <div className={isNew ? undefined : 'editor-layout'}>
          <div className="editor-main">
            <BeerCrafter recipe={recipe} />
            {recipe.kind !== 'maintenance' && (
              <ConditioningFields recipe={recipe} change={update} />
            )}
            <section className="panel">
              <SectionHeading
                title={recipe.kind === 'maintenance' ? 'Program details' : 'Recipe details'}
              />
              <div className="form-grid">
                <Field label="Program name">
                  <input
                    value={recipe.name}
                    maxLength={targetModel ? (targetModel === 'zymatic' ? 20 : 31) : 100}
                    onChange={(event) =>
                      update({
                        name: event.target.value,
                        native_program: { ...program, name: event.target.value },
                      })
                    }
                  />
                </Field>
                <RecipeStyleField value={recipe.style} change={(style) => update({ style })} />
              </div>
              <Field label="Description">
                <textarea
                  rows={2}
                  value={recipe.description}
                  onChange={(event) => update({ description: event.target.value })}
                />
              </Field>
              <div className="form-grid">
                <Field label="Program type">
                  <select
                    disabled={!!program.z_pak || !!program.z_cloud}
                    value={recipe.kind}
                    onChange={(event) => update({ kind: event.target.value })}
                  >
                    <option value="native-program">
                      {kindLabel('native-program', recipe.source_model)}
                    </option>
                    <option value="maintenance">Cleaning program</option>
                  </select>
                </Field>
                <Field
                  label="Source machine"
                  hint="Flow paths follow the original program for this machine."
                >
                  <input readOnly value={modelLabel(recipe.source_model)} />
                </Field>
              </div>
              <Field label="Tags">
                <input
                  value={tags}
                  onChange={(event) => {
                    setTags(event.target.value)
                    setDirty(true)
                  }}
                />
              </Field>
              {recipe.kind !== 'maintenance' && !original.loading && !original.data?.brew_sheet && (
                <ArchivedIngredients product={original.data?.marketplace} />
              )}
            </section>
            <section className="panel">
              {recoverKit && (
                <Button
                  variant="secondary"
                  onClick={() =>
                    update({ native_program: { ...program, z_pak: structuredClone(recoverKit) } })
                  }
                >
                  Restore original Z adapter settings
                </Button>
              )}
              <ProgramFields
                title={kindLabel(recipe.kind, recipe.source_model)}
                model={recipe.source_model}
                archived
                targetModel={targetModel}
                program={program}
                onChange={(value) => update({ native_program: value })}
              />
            </section>
            <section className="panel">
              <SectionHeading title="Preparation & notes" />
              <Field label="Program notes">
                <textarea
                  rows={5}
                  value={recipe.notes}
                  onChange={(event) => update({ notes: event.target.value })}
                />
              </Field>
              <Provenance value={recipe.provenance} />
            </section>
          </div>
          <aside className="editor-aside">
            {!isNew && (
              <div className="editor-tools">
                <Button
                  variant="ghost"
                  disabled={dirty || busy}
                  onClick={async () => {
                    try {
                      await download(
                        `/recipes/${recipe.id}/export?format=json`,
                        `${slug(recipe.name)}.json`
                      )
                    } catch (error) {
                      setError(errorMessage(error))
                    }
                  }}
                >
                  <Download size={15} />
                  Export program JSON
                </Button>
                {program.z_pak && (
                  <Button
                    variant="ghost"
                    disabled={dirty || busy}
                    onClick={async () => {
                      try {
                        await download(
                          `/recipes/${recipe.id}/export?format=z-picopak`,
                          `${slug(recipe.name)}-z-picopak.json`
                        )
                      } catch (error) {
                        setError(errorMessage(error))
                      }
                    }}
                  >
                    <Download size={15} /> Export for Z PicoPak adapter
                  </Button>
                )}
                <p className="help-text">
                  Machine-only programs use JSON. BeerXML export requires an ingredient recipe.
                </p>
                <Button variant="ghost" onClick={() => setRevisions(true)}>
                  <History size={15} />
                  Revision history
                </Button>
                <Button
                  variant="ghost"
                  onClick={() => {
                    const name = `${recipe.name} copy`
                    hub.setDraft({
                      ...recipe,
                      id: '',
                      revision: 0,
                      tags: tags
                        .split(',')
                        .map((tag) => tag.trim())
                        .filter(Boolean),
                      name,
                      native_program: { ...copyProgram(program), name },
                    })
                    hub.navigate('/recipes/new')
                  }}
                >
                  <Copy size={15} />
                  Duplicate program
                </Button>
                <Button variant="ghost" className="danger-text" onClick={() => setRemove(true)}>
                  <Trash2 size={15} />
                  Delete program
                </Button>
              </div>
            )}
          </aside>
        </div>
      </fieldset>
      {transfer && (
        <TransferDialog
          recipes={[recipe]}
          initialDeviceID={recipe.source_model === 'zymatic' ? stockTarget : undefined}
          initialSelection={[recipe.id]}
          onClose={() => setTransfer(false)}
        />
      )}
      {revisions && (
        <ProgramRevisions
          id={recipe.id}
          onClose={() => setRevisions(false)}
          onLoad={(old) => {
            setRecipe({ ...old, id: recipe.id, revision: recipe.revision })
            setTags((old.tags || []).join(', '))
            setDirty(true)
            setRevisions(false)
          }}
        />
      )}
      {remove && (
        <Confirm
          title="Delete this library program?"
          description="Saved copies on your machines and existing brew history remain available."
          label="Delete program"
          danger
          busy={busy}
          onClose={() => setRemove(false)}
          onConfirm={async () => {
            setBusy(true)
            try {
              await api(`/recipes/${recipe.id}`, { method: 'DELETE' })
              deleteAuthoringDrafts(target)
              setDirty(false)
              await hub.refresh()
              if (mounted.current) hub.navigate('/recipes')
            } catch (error) {
              setError(errorMessage(error))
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
function ProgramRevisions({
  id,
  onClose,
  onLoad,
}: {
  id: string
  onClose: () => void
  onLoad: (recipe: Recipe) => void
}) {
  const resource = useResource<Recipe[]>(`/recipes/${id}/revisions`)
  return (
    <Modal title="Program revision history" onClose={onClose}>
      <p>Load a previous version, then save it as a new revision.</p>
      <ErrorBanner message={resource.error} />
      {resource.loading ? (
        <Loading />
      ) : (
        <div className="revision-list">
          {resource.data?.map((recipe) => (
            <div key={recipe.revision}>
              <div>
                <strong>Revision {recipe.revision}</strong>
                <small>
                  {dateLabel(recipe.updated_at)} · {recipe.name}
                </small>
              </div>
              <Button variant="secondary" onClick={() => onLoad(recipe)}>
                Load revision
              </Button>
            </div>
          ))}
        </div>
      )}
    </Modal>
  )
}
