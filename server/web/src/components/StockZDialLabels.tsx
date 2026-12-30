export type StockZLabelChange = { source: string; label: string; step?: number }

export function StockZDialLabels({ changes }: { changes?: StockZLabelChange[] }) {
  if (!changes?.length) return null
  return (
    <section>
      <h4>Labels on the Z</h4>
      <ul>
        {changes.map(({ source, label, step }) => (
          <li key={step || 'recipe'}>
            {step ? `Step ${step}` : 'Recipe name'} · “{source}” appears as “{label}”
          </li>
        ))}
      </ul>
    </section>
  )
}
