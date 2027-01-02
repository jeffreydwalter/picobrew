import { useState } from 'react'
import { useHub } from '../context'
import { api, errorMessage } from '../lib/api'
import { dateLabel, temperature } from '../lib/utils'
import type { BrewDetail, Conditioning } from '../types'
import { Button, Field, SectionHeading, ErrorBanner } from './ui'
import { useAuthoringDraft } from './AuthoringDraft'

// Each journal action submits its own field, even if the operator leaves while it saves.
function useConditioningInput(brewId: string, field: 'plan' | 'stage' | 'time', revision: number) {
  const [value, setValue] = useState('')
  const draft = useAuthoringDraft({
    scope: 'conditioning-' + field,
    record: brewId,
    revision,
    value,
    dirty: value !== '',
    restore: setValue,
    discard: () => setValue(''),
    validate: (input) => typeof input === 'string',
  })
  return {
    value,
    setValue,
    notice: draft.notice,
    clear: () => {
      draft.clear()
      setValue('')
    },
  }
}

export function ConditioningJournal({
  brew,
  update,
  reload,
}: {
  brew: BrewDetail
  update: (value: Conditioning) => void
  reload: () => void
}) {
  const { recipes, unit } = useHub()
  const plan = brew.conditioning
  const stages = plan?.stages ?? []
  const choices = recipes.filter(
    (r) =>
      r.fermentation?.length ||
      r.carbonation?.method ||
      r.carbonation?.volumes ||
      r.carbonation?.temperature_c !== undefined
  )
  // Stages are append-only, and each start and finish is recorded once. A change
  // to one kind of entry leaves unrelated drafts on their original baseline.
  const timestamps = stages.reduce(
    (count, stage) => count + Number(!!stage.started_at) + Number(!!stage.completed_at),
    0
  )
  const planInput = useConditioningInput(brew.id, 'plan', stages.length)
  const stageInput = useConditioningInput(brew.id, 'stage', stages.length)
  const timeInput = useConditioningInput(brew.id, 'time', timestamps)
  const selectedRecipe = choices.find((recipe) => recipe.id === planInput.value)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function record(action: string, fields: Record<string, unknown> = {}) {
    setBusy(true)
    setError('')
    try {
      const result = await api<Conditioning>(
        '/brews/' + encodeURIComponent(brew.id) + '/conditioning',
        {
          method: 'POST',
          body: {
            revision: plan?.revision ?? 0,
            action,
            ...fields,
            ...(timeInput.value && (action === 'start' || action === 'finish')
              ? { at: new Date(timeInput.value).toISOString() }
              : {}),
          },
        }
      )
      update(result)
      if (action === 'add') stageInput.clear()
      if (action === 'start' || action === 'finish') timeInput.clear()
      if (result.stages?.length) planInput.clear()
    } catch (e) {
      setError(errorMessage(e))
      reload()
    } finally {
      setBusy(false)
    }
  }
  return (
    <section className="panel">
      <SectionHeading
        title="Fermentation and carbonation"
        description={
          plan?.recipe_name
            ? plan.recipe_name + ' · Recipe revision ' + plan.recipe_revision
            : 'Track the stages you carry out after brewing.'
        }
      />
      <ErrorBanner message={error} />
      {!stages.length && choices.length > 0 && (
        <div className="form-grid">
          <Field label="Use a recipe plan">
            <select
              disabled={busy}
              value={planInput.value}
              onChange={(e) => planInput.setValue(e.target.value)}
            >
              <option value="">Choose a recipe</option>
              {choices.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </select>
          </Field>
          <Button
            variant="secondary"
            disabled={busy || !selectedRecipe}
            onClick={() =>
              void record('use_recipe', {
                recipe_id: planInput.value,
                recipe_revision: selectedRecipe?.revision,
              })
            }
          >
            Use plan
          </Button>
          {planInput.notice}
        </div>
      )}
      {!!stages.length && (
        <>
          <div className="table-scroll">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Stage</th>
                  <th>Target</th>
                  <th>Started</th>
                  <th>Completed</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {stages.map((s, i) => (
                  <tr key={i}>
                    <td>{s.name}</td>
                    <td>
                      {[
                        s.target_c !== undefined && temperature(s.target_c * 1.8 + 32, unit),
                        s.days && s.days + ' days',
                        s.volumes && s.volumes + ' volumes CO₂',
                      ]
                        .filter(Boolean)
                        .join(' · ') || '—'}
                    </td>
                    <td>{s.started_at ? dateLabel(s.started_at) : '—'}</td>
                    <td>{s.completed_at ? dateLabel(s.completed_at) : '—'}</td>
                    <td>
                      {!s.completed_at && (
                        <Button
                          variant="secondary"
                          aria-label={(s.started_at ? 'Complete ' : 'Start ') + s.name}
                          disabled={busy}
                          onClick={() =>
                            void record(s.started_at ? 'finish' : 'start', { stage: i })
                          }
                        >
                          {s.started_at ? 'Complete' : 'Start'}
                        </Button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <Field label="Recorded at" hint="Leave blank to record the current time.">
            <input
              type="datetime-local"
              disabled={busy}
              value={timeInput.value}
              onChange={(e) => timeInput.setValue(e.target.value)}
            />
          </Field>
          {timeInput.notice}
        </>
      )}
      <div className="form-grid">
        <Field label="Additional stage">
          <input
            placeholder="e.g. Dry hop"
            maxLength={512}
            disabled={busy}
            value={stageInput.value}
            onChange={(e) => stageInput.setValue(e.target.value)}
          />
        </Field>
        <Button
          variant="secondary"
          disabled={busy || !stageInput.value.trim()}
          onClick={() => void record('add', { name: stageInput.value })}
        >
          Add stage to brew
        </Button>
      </div>
      {stageInput.notice}
    </section>
  )
}
