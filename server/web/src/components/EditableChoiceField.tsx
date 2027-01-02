import { useEffect, useId, useRef, useState } from 'react'
import { ChevronDown } from 'lucide-react'

export function EditableChoiceField({
  value,
  change,
  options,
  label,
  listLabel,
  placeholder,
  required,
  disabled,
  className,
  offerCustomChoice = false,
}: {
  value: string
  change: (value: string) => void
  options: string[]
  label: string
  listLabel: string
  placeholder: string
  required?: boolean
  disabled?: boolean
  className?: string
  offerCustomChoice?: boolean
}) {
  const list = useId()
  const input = useRef<HTMLInputElement>(null)
  const [open, setOpen] = useState(false)
  const [filter, setFilter] = useState('')
  const [active, setActive] = useState(-1)
  const query = filter.trim().toLowerCase()
  const matches = options.filter((name) => name.toLowerCase().includes(query))
  const exact = matches.find((name) =>
    offerCustomChoice ? name.toLowerCase() === query : name === filter.trim()
  )
  const custom = offerCustomChoice && !!query && !exact
  const choices = custom ? [...matches, filter.trim()] : matches
  const expanded = open && choices.length > 0
  useEffect(() => {
    if (open && active >= 0)
      document.getElementById(list + '-' + active)?.scrollIntoView?.({ block: 'nearest' })
  }, [open, active, list])
  function show() {
    setFilter('')
    setActive(-1)
    setOpen(true)
  }
  function select(name: string) {
    change(name)
    setOpen(false)
    setActive(-1)
  }
  return (
    <div
      className={className ? `field ${className}` : 'field'}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) setOpen(false)
      }}
    >
      <label className="field-label" htmlFor={list + '-input'}>
        {label}
      </label>
      <div className="style-control">
        <input
          ref={input}
          id={list + '-input'}
          role="combobox"
          aria-autocomplete="list"
          aria-expanded={expanded}
          aria-controls={list}
          aria-activedescendant={expanded && choices[active] ? list + '-' + active : undefined}
          autoComplete="off"
          placeholder={placeholder}
          required={required}
          disabled={disabled}
          value={value}
          onFocus={show}
          onClick={() => {
            if (!expanded) show()
          }}
          onChange={(e) => {
            setFilter(e.target.value)
            change(e.target.value)
            setActive(-1)
            setOpen(true)
          }}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing) return
            if (e.key === 'Escape' && open) {
              e.preventDefault()
              setOpen(false)
            }
            if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
              e.preventDefault()
              if (!expanded) {
                show()
                setActive(e.key === 'ArrowDown' ? 0 : options.length - 1)
              } else
                setActive(
                  e.key === 'ArrowDown'
                    ? Math.min(active + 1, choices.length - 1)
                    : active <= 0
                      ? choices.length - 1
                      : active - 1
                )
            }
            if (e.key === 'Enter' && open) {
              e.preventDefault()
              select(choices[active] ?? exact ?? value.trim())
            }
          }}
        />
        {options.length > 0 && (
          <button
            type="button"
            className="style-toggle"
            aria-label={'Show ' + listLabel.toLowerCase()}
            disabled={disabled}
            tabIndex={-1}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => {
              if (expanded) setOpen(false)
              else {
                input.current?.focus()
                show()
              }
            }}
          >
            <ChevronDown size={16} />
          </button>
        )}
        <ul role="listbox" id={list} aria-label={listLabel} hidden={!expanded}>
          {open &&
            choices.map((name, i) => (
              <li
                key={name}
                role="option"
                id={list + '-' + i}
                aria-selected={i === active}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => select(name)}
              >
                {custom && i === matches.length ? 'Use “' + name + '”' : name}
              </li>
            ))}
        </ul>
      </div>
    </div>
  )
}
