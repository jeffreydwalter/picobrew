import { useEffect, useState } from 'react'
import { useHub } from '../context'
import { listAuthoringDrafts } from '../lib/authoringDrafts'

const scopes = [
  ['ingredient-recipe', 'Untitled recipe'],
  ['native-program', 'Untitled machine program'],
  ['z-program', 'Untitled Z program'],
  ['program-brewer-selection', 'Choose a brewer'],
  ['recipe-import', 'Recipe import'],
] as const

type RecipeFields = { recipe?: { name?: string }; guide?: { draft?: { name?: string } } }

function localRecipes(demo: boolean) {
  const routes = new Map<string, { title: string; updatedAt: number }>()
  for (const [scope, fallback] of scopes) {
    for (const { record, value, updatedAt } of listAuthoringDrafts<RecipeFields>(demo, scope)) {
      let route = record
      if (scope === 'recipe-import') {
        if (record !== 'json' && record !== 'beerxml') continue
        route = '/recipes?import=' + record
      } else if (!record.startsWith('/recipes/')) {
        continue
      }
      if (routes.has(route)) continue
      const name = value?.guide?.draft?.name || value?.recipe?.name
      routes.set(route, {
        title: typeof name === 'string' && name.trim() ? name.trim() : fallback,
        updatedAt,
      })
    }
  }
  return Array.from(routes, ([route, entry]) => ({ route, ...entry })).sort(
    (a, b) => b.updatedAt - a.updatedAt
  )
}

export function LocalRecipeDrafts() {
  const { session } = useHub()
  const demo = !!session?.demo
  const [entries, setEntries] = useState(() => localRecipes(demo))
  useEffect(() => {
    const refresh = () => setEntries(localRecipes(demo))
    refresh()
    // The library can stay open while another tab edits, saves or discards a draft.
    window.addEventListener('storage', refresh)
    window.addEventListener('focus', refresh)
    return () => {
      window.removeEventListener('storage', refresh)
      window.removeEventListener('focus', refresh)
    }
  }, [demo])
  if (!session?.authenticated || !entries.length) return null
  return (
    <section className="panel" aria-label="Recipe drafts on this browser">
      <h2>Drafts on this browser</h2>
      <ul className="library-list">
        {entries.map(({ route, title }) => (
          <li key={route}>
            <a href={'#' + route}>
              <strong className="library-name">{title}</strong>
              <span>Resume draft</span>
            </a>
          </li>
        ))}
      </ul>
    </section>
  )
}
