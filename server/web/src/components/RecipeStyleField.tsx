import { useMemo } from 'react'
import { useHub } from '../context'
import { brewingReference } from '../lib/beerCrafter'
import { EditableChoiceField } from './EditableChoiceField'

export function RecipeStyleField({
  value,
  change,
  label = 'Style',
}: {
  value: string
  change: (name: string) => void
  label?: string
}) {
  const { recipes } = useHub()
  const styles = useMemo(() => {
    const names = new Map<string, string>()
    for (const style of [
      ...brewingReference.styles.map((s) => s.name),
      ...recipes.map((r) => r.style),
    ]) {
      const name = style?.trim()
      if (name && !names.has(name.toLowerCase())) names.set(name.toLowerCase(), name)
    }
    return [...names.values()].sort((a, b) => a.localeCompare(b))
  }, [recipes])
  return (
    <EditableChoiceField
      value={value}
      change={change}
      options={styles}
      label={label}
      listLabel="Beer styles"
      placeholder="Search or enter a style"
      className="recipe-style-field"
      offerCustomChoice
    />
  )
}
