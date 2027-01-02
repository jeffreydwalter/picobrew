import type { CSSProperties } from 'react'
import type { BoardDesign } from '../types'

// The Hub loads nothing from outside, so each choice uses fonts already on the
// screen showing the board.
const fonts: Record<BoardDesign['font'], string> = {
  sans: 'inherit',
  serif: "Georgia, 'Times New Roman', 'DejaVu Serif', serif",
  condensed: "'Avenir Next Condensed', 'Roboto Condensed', 'Arial Narrow', Impact, sans-serif",
  handwritten: "'Chalkboard SE', 'Segoe Print', 'Comic Neue', 'Comic Sans MS', cursive",
  monospace: "'SFMono-Regular', Consolas, 'DejaVu Sans Mono', monospace",
}
const sizes: BoardDesign['text_size'][] = ['small', 'medium', 'large']

// How a wall screen is divided for each number of taps. Names and text are
// percentages of its height, for small, medium and large.
interface WallPlan {
  taps: number
  list: number
  cards: number
  names: number[]
  text: number[]
}
const wallPlans: WallPlan[] = [
  { taps: 1, list: 1, cards: 1, names: [9, 10.5, 12], text: [3.4, 3.7, 4] },
  { taps: 2, list: 1, cards: 2, names: [6, 7, 8], text: [3, 3.2, 3.5] },
  { taps: 3, list: 1, cards: 3, names: [4.5, 5, 5.5], text: [3, 3.2, 3.4] },
  { taps: 4, list: 2, cards: 2, names: [4, 4.5, 5], text: [2.6, 2.8, 3] },
  { taps: 6, list: 3, cards: 3, names: [3.3, 3.6, 4], text: [2.6, 2.6, 2.6] },
  { taps: 12, list: 4, cards: 4, names: [2.9, 3.1, 3.3], text: [2.2, 2.2, 2.2] },
]
// More taps than the last plan do not fit one screen, so that board runs long.
export const wallPlan = (taps: number) => wallPlans.find((plan) => taps <= plan.taps)

export function boardStyle(design: BoardDesign | undefined, taps: number) {
  if (!design) return
  const { background, surface, text, muted, accent, line } = design.colors
  const size = sizes.indexOf(design.text_size)
  const plan = wallPlan(taps)
  return {
    '--hub-paper': background,
    '--hub-surface': surface,
    '--hub-ink': text,
    '--hub-muted': muted,
    '--hub-subtle': muted,
    '--hub-copper': accent,
    '--hub-line': line,
    '--board-font': fonts[design.font],
    '--board-scale': [0.85, 1, 1.25][size],
    ...(plan && {
      '--board-columns': design.layout === 'list' ? plan.list : plan.cards,
      '--board-name': plan.names[size],
      '--board-text': plan.text[size],
    }),
  } as CSSProperties
}

export const hiddenLabels: Record<BoardDesign['hidden'][number], string> = {
  brewery: 'brewery',
  style: 'style',
  description: 'description',
  abv: 'ABV',
  ibu: 'IBU',
}

// Local recovery data can outlive the version of the designer that wrote it.
export function isBoardDesign(value: unknown): value is BoardDesign {
  if (!value || typeof value !== 'object') return false
  const look = value as Record<string, unknown>
  const choices: Record<string, readonly string[]> = {
    layout: ['list', 'cards', 'centered'],
    font: Object.keys(fonts),
    text_size: sizes,
    tap_numbers: ['plain', 'circle', 'block'],
    borders: ['none', 'line', 'double', 'dashed'],
    pattern: ['none', 'dots', 'grid', 'stripes'],
  }
  if (
    !Object.entries(choices).every(
      ([key, allowed]) => typeof look[key] === 'string' && allowed.includes(look[key])
    )
  )
    return false
  if (
    !Array.isArray(look.hidden) ||
    !look.hidden.every((field) => typeof field === 'string' && Object.hasOwn(hiddenLabels, field))
  )
    return false
  if (!look.colors || typeof look.colors !== 'object') return false
  const colors = look.colors as Record<string, unknown>
  return ['background', 'surface', 'text', 'muted', 'accent', 'line'].every(
    (key) => typeof colors[key] === 'string' && /^#[0-9a-f]{6}$/i.test(colors[key])
  )
}

export interface StarterLook {
  name: string
  description: string
  design: BoardDesign | null
}
export const starterLooks: StarterLook[] = [
  { name: 'Standard', description: 'Same colors as the Hub', design: null },
  {
    name: 'Chalkboard',
    description: 'Dark green with yellow numbers',
    design: {
      layout: 'list',
      font: 'handwritten',
      text_size: 'medium',
      tap_numbers: 'circle',
      borders: 'dashed',
      pattern: 'none',
      colors: {
        background: '#232b28',
        surface: '#2b3531',
        text: '#f4f1e6',
        muted: '#c3cabf',
        accent: '#f2c14e',
        line: '#66736b',
      },
      hidden: [],
    },
  },
  {
    name: 'Beer hall',
    description: 'Cream with navy and red',
    design: {
      layout: 'centered',
      font: 'serif',
      text_size: 'medium',
      tap_numbers: 'plain',
      borders: 'double',
      pattern: 'none',
      colors: {
        background: '#f7efdc',
        surface: '#fffaf0',
        text: '#1f2a44',
        muted: '#59566a',
        accent: '#9b2d23',
        line: '#b79f6e',
      },
      hidden: [],
    },
  },
  {
    name: 'Late shift',
    description: 'Near black with orange',
    design: {
      layout: 'cards',
      font: 'condensed',
      text_size: 'medium',
      tap_numbers: 'block',
      borders: 'line',
      pattern: 'grid',
      colors: {
        background: '#101418',
        surface: '#1a2027',
        text: '#f5f7fa',
        muted: '#a9b4c0',
        accent: '#ff9f43',
        line: '#35404c',
      },
      hidden: [],
    },
  },
]
