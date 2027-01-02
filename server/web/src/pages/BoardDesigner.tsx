import { useRef, useState } from 'react'
import { Beer, ExternalLink, Loader2, Sparkles, Undo2 } from 'lucide-react'
import { isAIEnabled } from '../lib/ai'
import { useHub, useResource } from '../context'
import { api, APIError, errorMessage } from '../lib/api'
import { hiddenLabels, isBoardDesign, starterLooks } from '../lib/boardDesign'
import { useAuthoringDraft } from '../components/AuthoringDraft'
import type { AIResult, AISettings, BoardDesign, TapBoard, TapList } from '../types'
import {
  Button,
  Empty,
  ErrorBanner,
  Field,
  Loading,
  PageTitle,
  SectionHeading,
} from '../components/ui'
import { BoardPicture } from '../components/BoardView'
import './taps.scss'

type Look = BoardDesign | null
interface BoardDraft {
  look?: Look
  prompt: string
}
function validDraft(value: unknown): value is BoardDraft {
  if (!value || typeof value !== 'object') return false
  const draft = value as Partial<BoardDraft>
  return (
    typeof draft.prompt === 'string' &&
    draft.prompt.length <= 2000 &&
    (draft.look === undefined || draft.look === null || isBoardDesign(draft.look))
  )
}
const same = (a: Look, b: Look) => JSON.stringify(a) === JSON.stringify(b)
function problem(error: unknown) {
  if (!(error instanceof APIError)) return 'Can’t reach the Hub. Try again when it’s back.'
  if (error.code === 'ai_not_configured')
    return 'AI is off. Your look hasn’t changed. Turn on AI in Settings, then try again.'
  return errorMessage(error)
}

export default function BoardDesigner() {
  const taps = useResource<TapList>('/taps')
  const settings = useResource<AISettings>('/ai/settings')
  if (taps.error && !taps.data) return <ErrorBanner message={taps.error} retry={taps.reload} />
  if (!taps.data || (settings.loading && !settings.data))
    return <Loading label="Loading the guest board…" />
  return <Designer opened={taps.data} settings={settings.data} settingsError={settings.error} />
}

function Designer({
  opened,
  settings,
  settingsError,
}: {
  opened: TapList
  settings: AISettings | null
  settingsError: string
}) {
  const hub = useHub()
  const [list, setList] = useState(opened)
  // Each look tried since the last save. The last one is in the preview.
  const [looks, setLooks] = useState<Look[]>([opened.design || null])
  // The look guests had before the last save.
  const [previous, setPrevious] = useState<Look>()
  const [prompt, setPrompt] = useState('')
  const [reply, setReply] = useState<string[]>([])
  const [requestError, setRequestError] = useState('')
  const [saveError, setSaveError] = useState('')
  const [asking, setAsking] = useState(false)
  const [saving, setSaving] = useState(false)
  const [below, setBelow] = useState<number[]>([])
  const undo = useRef<HTMLDivElement>(null)
  const look = looks[looks.length - 1]
  const changed = !same(look, list.design || null)
  const busy = asking || saving
  const canGoBack = looks.length > 1 || previous !== undefined
  const enabled = isAIEnabled(settings)
  const draft = useAuthoringDraft<BoardDraft>({
    scope: 'board-design',
    record: 'guest-board',
    revision: list.revision,
    value: { ...(changed && { look }), prompt },
    dirty: changed || prompt !== '',
    validate: validDraft,
    restore: (saved) => {
      const published = list.design || null
      setLooks(
        saved.look === undefined || same(saved.look, published)
          ? [published]
          : [published, saved.look]
      )
      setPrompt(saved.prompt)
      clearMessages()
    },
    discard: () => {
      setLooks([list.design || null])
      setPrompt('')
      setReply([])
      setRequestError('')
    },
  })
  function clearMessages() {
    setReply([])
    setRequestError('')
    setSaveError('')
  }
  function show(next: Look) {
    clearMessages()
    if (!same(next, look)) setLooks([...looks, next])
  }
  function goBack() {
    if (busy || !canGoBack) return
    if (looks.length > 1) {
      clearMessages()
      setLooks(looks.slice(0, -1))
    } else if (previous !== undefined) show(previous)
  }
  async function ask() {
    const asked = prompt
    if (busy || !asked.trim()) return
    clearMessages()
    setAsking(true)
    try {
      const next = await api<AIResult>('/ai/assist', {
        method: 'POST',
        body: { mode: 'board', prompt: asked, ...(look ? { design: look } : {}) },
      })
      if (next.design) show(next.design)
      setReply([
        next.text,
        ...(next.design && !look
          ? ['This look uses a new layout. Only Standard keeps the original one.']
          : []),
        ...next.limitations,
      ])
      // Keep anything typed while the request was running.
      setPrompt((current) => (current === asked ? '' : current))
    } catch (error) {
      setRequestError(problem(error))
    } finally {
      setAsking(false)
    }
  }
  async function save() {
    if (busy || !changed) return
    clearMessages()
    setSaving(true)
    try {
      const next = await api<TapList>('/taps/design', {
        method: 'PUT',
        body: { design: look, revision: list.revision },
      })
      draft.clear()
      setPrevious(list.design || null)
      setList({ ...list, design: next.design, revision: next.revision })
      setLooks([next.design || null])
      hub.notify('Look saved.')
    } catch (error) {
      if (error instanceof APIError && error.status === 409) {
        try {
          const latest = await api<TapList>('/taps')
          if (latest.revision !== list.revision) {
            draft.flush()
            setList(latest)
            setLooks([latest.design || null])
            setPrompt('')
            setPrevious(undefined)
            setSaveError(
              'The tap list changed somewhere else. Review the current look before restoring your draft.'
            )
          } else setSaveError(problem(error))
        } catch (error) {
          setSaveError(problem(error))
        }
      } else setSaveError(problem(error))
    } finally {
      setSaving(false)
    }
  }
  const title = (
    <PageTitle
      title="Guest board look"
      description="Try a look below. Guests won’t see it until you save."
      back={() => hub.navigate('/taps')}
      actions={
        list.guest_board && (
          <a className="button secondary" href="#/board" target="_blank" rel="noreferrer">
            <ExternalLink size={16} />
            Guest board
          </a>
        )
      }
    />
  )
  if (!list.taps)
    return (
      <>
        {title}
        <section className="panel">
          <Empty
            icon={<Beer size={26} />}
            title="No taps yet"
            description="Set up your taps first, then choose how the board looks."
            action={<Button onClick={() => hub.navigate('/taps')}>Go to Taps</Button>}
          />
        </section>
      </>
    )
  const boardFor = (design: Look): TapBoard => ({
    name: list.name,
    demo: hub.session.demo,
    design: design || undefined,
    taps: Array.from({ length: list.taps }, (_, index) => ({
      tap: index + 1,
      beer: list.kegs.find((keg) => keg.tap === index + 1) || null,
      tapped_at: null,
    })),
  })
  const status = changed
    ? `Preview only. ${list.guest_board ? 'Guests still see the saved look.' : 'The guest board is off.'}`
    : `Saved. ${list.guest_board ? 'Guests see this look.' : 'The guest board is off.'}`
  const request = (
    <section className="panel">
      <form
        className="board-request"
        onSubmit={(event) => {
          event.preventDefault()
          void ask()
        }}
      >
        <Field label="What should the board look like?">
          <textarea
            rows={3}
            disabled={saving}
            maxLength={2000}
            value={prompt}
            onChange={(event) => setPrompt(event.target.value)}
            placeholder="For example: dark green, large text, no IBU"
          />
        </Field>
        <Button type="submit" aria-disabled={busy || !prompt.trim()}>
          {asking ? <Loader2 size={16} className="spin" /> : <Sparkles size={16} />}
          {asking ? 'Working…' : 'Try it'}
        </Button>
        <div className="board-reply" role="status">
          {asking ? (
            <p>This can take a minute. Nothing changes for guests.</p>
          ) : (
            reply.map((line) => <p key={line}>{line}</p>)
          )}
        </div>
        <ErrorBanner message={requestError} />
        <small>
          Your AI service gets your request, the current look and the number of taps. It does not
          get your tap list.
        </small>
      </form>
    </section>
  )
  return (
    <>
      {title}
      {draft.notice && (
        <fieldset className="board-draft" aria-label="Board draft" disabled={busy}>
          {draft.notice}
        </fieldset>
      )}
      <div className="board-designer">
        <div>
          {enabled && request}
          <section className="panel">
            <SectionHeading title={enabled ? 'Or pick a look' : 'Pick a look'} />
            <ul className="board-looks">
              {starterLooks.map(({ name, description, design }) => (
                <li key={name}>
                  <BoardPicture board={boardFor(design)} />
                  <button
                    aria-pressed={same(design, look)}
                    aria-disabled={busy}
                    onClick={() => !busy && show(design)}
                  >
                    {name}
                    <small>{description}</small>
                  </button>
                </li>
              ))}
            </ul>
          </section>
          {!enabled && (
            <section className="panel board-request">
              {settingsError ? (
                <ErrorBanner message={settingsError} />
              ) : (
                <p>To ask for your own look, turn on AI in Settings.</p>
              )}
              <Button variant="secondary" onClick={() => hub.navigate('/settings')}>
                Open Settings
              </Button>
            </section>
          )}
        </div>
        <div className="board-side">
          <section className="panel board-preview" aria-label="Preview">
            <div className="board-save" ref={undo}>
              <p role="status">{status}</p>
              <Button variant="secondary" aria-disabled={busy || !canGoBack} onClick={goBack}>
                <Undo2 size={16} />
                {looks.length < 2 && previous !== undefined
                  ? 'Go back to the previous look'
                  : 'Undo'}
              </Button>
              <Button aria-disabled={busy || !changed} onClick={() => void save()}>
                {saving ? 'Saving…' : 'Save look'}
              </Button>
            </div>
            <ErrorBanner message={saveError} />
            {!!below.length && (
              <p className="board-below">
                {below.length > 1
                  ? `Taps ${below[0]} to ${below[below.length - 1]} are`
                  : `Tap ${below[0]} is`}{' '}
                below the bottom of a wall screen.
                {enabled &&
                  !look?.hidden.includes('description') &&
                  ' Hiding descriptions may help.'}
              </p>
            )}
            <BoardPicture
              board={boardFor(look)}
              label="Your guest board on a wall screen"
              onMeasure={setBelow}
            />
          </section>
          {!!look?.hidden.length && (
            <section className="panel board-notes" aria-label="About this look">
              <div className="board-hidden">
                <span>
                  Hidden from guests: {look.hidden.map((field) => hiddenLabels[field]).join(', ')}
                </span>
                {look.hidden.map((field) => (
                  <Button
                    key={field}
                    variant="secondary"
                    aria-disabled={busy}
                    onClick={() => {
                      if (busy) return
                      // This button is about to go away, so move keyboard users to Undo.
                      undo.current?.querySelector('button')?.focus({ preventScroll: true })
                      show({ ...look, hidden: look.hidden.filter((hidden) => hidden !== field) })
                    }}
                  >
                    Show {hiddenLabels[field]}
                  </Button>
                ))}
              </div>
            </section>
          )}
        </div>
      </div>
    </>
  )
}
