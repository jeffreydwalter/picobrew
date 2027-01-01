import { useEffect, useState } from 'react'
import type { TapBoard as Board } from '../types'
import { api, APIError, errorMessage } from '../lib/api'
import { beerMeasurements, beerSource } from '../lib/taps'
import { ErrorBanner, Loading } from '../components/ui'
import './taps.scss'

export default function TapBoard() {
  const [board, setBoard] = useState<Board | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    const controller = new AbortController()
    async function load() {
      try {
        setBoard(await api<Board>('/tap-board', { signal: controller.signal }))
        setError('')
      } catch (error) {
        if (controller.signal.aborted) return
        // A connection drop keeps the last list. Turning the board off clears it.
        if (error instanceof APIError && error.status === 404) setBoard(null)
        setError(error instanceof APIError ? errorMessage(error) : 'Can’t reach the Hub.')
      }
    }
    void load()
    const timer = setInterval(load, 30000)
    return () => {
      controller.abort()
      clearInterval(timer)
    }
  }, [])
  if (!board)
    return (
      <main className="tap-board">
        {error ? <ErrorBanner message={error} /> : <Loading label="Loading the tap list…" />}
      </main>
    )
  return (
    <main className="tap-board">
      <header>
        <h1>{board.name || 'On tap'}</h1>
        {board.demo && <span className="simulation-badge">SIMULATION</span>}
      </header>
      {error && (
        <p className="muted" role="status">
          Connection lost. This list may be out of date.
        </p>
      )}
      <ol>
        {board.taps.map(({ tap, beer }) => (
          <li key={tap} aria-label={`Tap ${tap}`}>
            <span className="tap-number" aria-hidden="true">
              {tap}
            </span>
            {beer ? (
              <div>
                <h2>{beer.name}</h2>
                {beerSource(beer) && <p>{beerSource(beer)}</p>}
                {beer.description && <p className="tap-description">{beer.description}</p>}
                {beerMeasurements(beer) && <strong>{beerMeasurements(beer)}</strong>}
              </div>
            ) : (
              <h2 className="empty-tap">Empty</h2>
            )}
          </li>
        ))}
      </ol>
    </main>
  )
}
