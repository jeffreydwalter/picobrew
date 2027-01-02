import type { Brew, GuestBeer, Keg } from '../types'
import { formatNumber } from './recipeDisplay'

export const kegStates: Record<Keg['state'], string> = {
  conditioning: 'Conditioning',
  ready: 'Ready',
  tapped: 'On tap',
  finished: 'Finished',
}
export function canFillKeg(brew: Brew) {
  return (
    ['brew', 'manual'].includes(brew.command) &&
    !['picoferm', 'picostill'].includes(brew.model) &&
    brew.state !== 'recording'
  )
}
export function beerSource(beer: GuestBeer) {
  return [beer.brewery, beer.style].filter(Boolean).join(' · ')
}
export function beerMeasurements(beer: GuestBeer) {
  return [
    beer.abv != null && `${formatNumber(beer.abv)}% ABV`,
    beer.ibu != null && `${formatNumber(beer.ibu)} IBU`,
  ]
    .filter(Boolean)
    .join(' · ')
}
export function kegOption(keg: Keg) {
  return [keg.name, keg.label, keg.filled_on && `Filled ${dayLabel(keg.filled_on)}`]
    .filter(Boolean)
    .join(' · ')
}
// Browsers offer crypto.randomUUID only over HTTPS, and many Hubs use HTTP.
export function newKegID() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) =>
    byte.toString(16).padStart(2, '0')
  ).join('')
}
export function dayLabel(value: string) {
  // A date without a time is local, not midnight UTC.
  const date = new Date(value.length === 10 ? value + 'T00:00' : value)
  return new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' }).format(date)
}
