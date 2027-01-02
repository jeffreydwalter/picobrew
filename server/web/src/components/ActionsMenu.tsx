import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react'
import { ChevronDown } from 'lucide-react'
import './actions-menu.scss'

export type ActionItem = { label: string; icon?: ReactNode; title?: string; tone?: 'danger' } & (
  | { onSelect: () => void; disabled?: boolean }
  | { href: string; download?: string | boolean; target?: '_blank' | '_self'; disabled?: boolean }
  | { items: ActionItem[] }
)

export function ActionsMenu({ items, label = 'Actions' }: { items: ActionItem[]; label?: string }) {
  const id = useId()
  const root = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  const [initialFocus, setInitialFocus] = useState<'first' | 'last' | null>(null)
  const open = initialFocus !== null

  useLayoutEffect(() => {
    if (!initialFocus || !menu.current || !root.current) return
    const popup = menu.current
    const anchor = root.current
    function position() {
      const rect = anchor.getBoundingClientRect()
      const width = document.documentElement.clientWidth || window.innerWidth
      const margin = 8
      const gap = 4
      const left = Math.max(
        margin,
        Math.min(rect.right - popup.offsetWidth, width - margin - popup.offsetWidth)
      )
      popup.style.left = left - rect.left + 'px'
      const below = window.innerHeight - rect.bottom - margin - gap
      const above = rect.top - margin - gap
      const upwards = below < popup.scrollHeight + 2 && above > below
      popup.style.top = upwards ? 'auto' : 'calc(100% + 4px)'
      popup.style.bottom = upwards ? 'calc(100% + 4px)' : 'auto'
      popup.style.maxHeight = Math.max(0, upwards ? above : below) + 'px'
    }
    position()
    const rows = popup.querySelectorAll<HTMLElement>('[role="menuitem"]')
    rows[initialFocus === 'last' ? rows.length - 1 : 0]?.focus()
    window.addEventListener('resize', position)
    window.addEventListener('scroll', position, true)
    return () => {
      window.removeEventListener('resize', position)
      window.removeEventListener('scroll', position, true)
    }
  }, [initialFocus])

  useEffect(() => {
    if (!open) return
    function dismiss(event: PointerEvent) {
      if (event.target instanceof Node && !root.current?.contains(event.target))
        setInitialFocus(null)
    }
    document.addEventListener('pointerdown', dismiss)
    return () => document.removeEventListener('pointerdown', dismiss)
  }, [open])

  function closeToTrigger() {
    trigger.current?.focus({ preventScroll: true })
    setInitialFocus(null)
  }

  function handleKey(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === 'Escape' || event.key === 'Tab') {
      if (event.key === 'Escape') event.preventDefault()
      // Native Tab and Shift+Tab continue from the trigger to adjacent controls.
      closeToTrigger()
      return
    }
    const rows = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('[role="menuitem"]'))
    const index = rows.indexOf(document.activeElement as HTMLElement)
    let next: number
    switch (event.key) {
      case 'Home':
        next = 0
        break
      case 'End':
        next = rows.length - 1
        break
      case 'ArrowDown':
        next = (index + 1) % rows.length
        break
      case 'ArrowUp':
        next = (index - 1 + rows.length) % rows.length
        break
      case ' ':
        if (rows[index] instanceof HTMLAnchorElement) {
          event.preventDefault()
          rows[index].click()
        }
        return
      default:
        return
    }
    event.preventDefault()
    rows[next]?.focus()
  }

  function renderItem(item: ActionItem): ReactNode {
    if ('items' in item) {
      return (
        item.items.length > 0 && (
          <div key={item.label} role="group" aria-label={item.label} className="actions-menu-group">
            <div aria-hidden="true" className="actions-menu-heading">
              {item.label}
            </div>
            {item.items.map(renderItem)}
          </div>
        )
      )
    }
    const row = {
      role: 'menuitem',
      tabIndex: -1,
      title: item.title,
      'data-tone': item.tone,
      'aria-disabled': item.disabled || undefined,
    }
    const content = (
      <>
        {item.icon && (
          <span aria-hidden="true" className="actions-menu-icon">
            {item.icon}
          </span>
        )}
        {item.label}
      </>
    )
    if ('href' in item) {
      return (
        <a
          key={item.label}
          {...row}
          href={item.disabled ? undefined : item.href}
          target={item.target}
          download={item.download}
          rel={item.target === '_blank' ? 'noopener noreferrer' : undefined}
          onClick={(event) => {
            if (item.disabled) event.preventDefault()
            else closeToTrigger()
          }}
        >
          {content}
        </a>
      )
    }
    return (
      <button
        key={item.label}
        type="button"
        {...row}
        onClick={() => {
          if (item.disabled) return
          // A dialog opened by this command can restore focus to this trigger.
          closeToTrigger()
          item.onSelect()
        }}
      >
        {content}
      </button>
    )
  }

  if (!items.length) return null
  return (
    <div
      className="actions-menu"
      ref={root}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) setInitialFocus(null)
      }}
    >
      <button
        type="button"
        className="button secondary"
        ref={trigger}
        id={id}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id + '-menu' : undefined}
        onClick={() => setInitialFocus(open ? null : 'first')}
        onKeyDown={(event) => {
          if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
            event.preventDefault()
            setInitialFocus(event.key === 'ArrowDown' ? 'first' : 'last')
          }
        }}
      >
        {label}
        <ChevronDown size={16} aria-hidden="true" />
      </button>
      {open && (
        <div
          id={id + '-menu'}
          className="actions-menu-popup"
          role="menu"
          aria-labelledby={id}
          ref={menu}
          onKeyDown={handleKey}
        >
          {items.map(renderItem)}
        </div>
      )}
    </div>
  )
}
