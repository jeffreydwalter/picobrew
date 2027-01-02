import { useLayoutEffect, useRef, useState } from 'react'
import type { TapBoard } from '../types'
import { boardStyle, wallPlan } from '../lib/boardDesign'
import { beerMeasurements, beerSource } from '../lib/taps'
import '../pages/taps.scss'

// BoardView draws the guest board and the owner's pictures of it.
export function BoardView({ board, notice }: { board: TapBoard; notice?: string }) {
  const { design } = board
  const hidden = new Set(design?.hidden)
  return (
    <div
      className="board-canvas"
      style={boardStyle(design, board.taps.length)}
      {...(design && {
        'data-layout': design.layout,
        'data-numbers': design.tap_numbers,
        'data-pattern': design.pattern,
        'data-borders': design.borders,
        'data-wall': wallPlan(board.taps.length) ? '' : undefined,
      })}
    >
      <div className="tap-board">
        <header>
          <h1>{board.name || 'On tap'}</h1>
          {board.demo && <span className="simulation-badge">SIMULATION</span>}
        </header>
        {notice && (
          <p className="muted" role="status">
            {notice}
          </p>
        )}
        <ol>
          {board.taps.map(({ tap, beer: saved }) => {
            const beer = saved && {
              ...saved,
              brewery: hidden.has('brewery') ? '' : saved.brewery,
              style: hidden.has('style') ? '' : saved.style,
              description: hidden.has('description') ? '' : saved.description,
              abv: hidden.has('abv') ? null : saved.abv,
              ibu: hidden.has('ibu') ? null : saved.ibu,
            }
            return (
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
            )
          })}
        </ol>
      </div>
    </div>
  )
}

const wall = { width: 1920, height: 1080 }

// BoardPicture shrinks a whole wall screen to fit its container. onMeasure gets
// the taps that do not fit on that screen.
export function BoardPicture({
  board,
  label,
  onMeasure,
}: {
  board: TapBoard
  label?: string
  onMeasure?: (below: number[]) => void
}) {
  const frame = useRef<HTMLDivElement>(null)
  const [scale, setScale] = useState(0)
  useLayoutEffect(() => {
    const element = frame.current
    if (!element) return
    const measure = () => setScale(element.clientWidth / wall.width)
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(measure)
    observer.observe(element)
    return () => observer.disconnect()
  }, [])
  const content = JSON.stringify(board)
  useLayoutEffect(() => {
    if (!onMeasure) return
    const items = [...(frame.current?.querySelectorAll<HTMLElement>('li') || [])]
    onMeasure(
      board.taps
        .filter((_, index) => items[index].offsetTop + items[index].offsetHeight > wall.height + 1)
        .map(({ tap }) => tap)
    )
  }, [content])
  return (
    <div
      ref={frame}
      className="board-picture"
      {...(label ? { role: 'img', 'aria-label': label } : { 'aria-hidden': true })}
    >
      <div style={{ ...wall, transform: `scale(${scale})` }}>
        <BoardView board={board} />
      </div>
    </div>
  )
}
