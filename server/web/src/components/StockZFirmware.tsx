import { useState } from 'react'
import { RefreshCw } from 'lucide-react'
import { useResource } from '../context'
import { api, errorMessage } from '../lib/api'
import { dateLabel } from '../lib/utils'
import { Button, ErrorBanner, Modal } from './ui'
import { StockZFactoryImages } from './StockZFactoryImages'

type Offer = {
  state:
    'available' | 'unavailable' | 'offered' | 'reported' | 'withdrawn' | 'expired' | 'confirmed'
  current_version: string
  target_version: string
  eligible: boolean
  expires_at?: string
  reason?: string
}

const statusLabels: Record<Offer['state'], string> = {
  available: 'Factory update available',
  unavailable: 'No factory update available',
  offered: 'Waiting for the brewer to request the update',
  reported: 'The Hub offered the download at check-in. Waiting for the brewer to report 0.0.119.',
  withdrawn: 'Update offer withdrawn',
  expired: 'Update offer expired',
  confirmed: 'The brewer checked in with the new firmware.',
}

export function StockZFirmware({
  machine,
  onClose,
  onDirect,
}: {
  machine: { name: string; uid: string }
  onClose: () => void
  onDirect: () => void
}) {
  const path = '/stock-z-sync/' + encodeURIComponent(machine.uid) + '/firmware'
  const status = useResource<Offer>(path, 10000)
  const [acknowledged, acknowledge] = useState(false)
  const [busy, setBusy] = useState(false)
  const [factoryFiles, setFactoryFiles] = useState(false)
  const [error, setError] = useState('')
  const offer = status.data
  const pending = offer?.state === 'offered' || offer?.state === 'reported'
  const available = offer?.eligible && !pending && offer.current_version === '0.0.116'
  async function change() {
    if (busy || status.error || !offer || (!pending && !(available && acknowledged))) return
    setBusy(true)
    setError('')
    try {
      const updated = await api<Offer>(
        path,
        pending
          ? { method: 'DELETE' }
          : {
              method: 'PUT',
              body: {
                uid: machine.uid,
                from_version: offer.current_version,
                to_version: offer.target_version,
                confirm_idle: true,
              },
            }
      )
      status.setData(updated)
      acknowledge(false)
      window.dispatchEvent(new Event('stock-brewers-changed'))
      status.reload()
    } catch (e) {
      setError(errorMessage(e))
      status.reload()
    } finally {
      setBusy(false)
    }
  }
  if (factoryFiles)
    return (
      <StockZFactoryImages
        initialVersion={offer?.current_version}
        onClose={() => setFactoryFiles(false)}
      />
    )
  return (
    <Modal
      title={machine.name + ' firmware'}
      onClose={() => {
        if (!busy) onClose()
      }}
      actions={
        <>
          <Button variant="secondary" disabled={busy} onClick={onClose}>
            Close
          </Button>
          {pending && (
            <Button
              variant="secondary"
              disabled={busy || !!status.error}
              onClick={() => void change()}
            >
              Withdraw offer
            </Button>
          )}
          {available && (
            <Button
              disabled={busy || !!status.error || !acknowledged}
              onClick={() => void change()}
            >
              Offer factory update
            </Button>
          )}
        </>
      }
    >
      <p>Module {machine.uid}</p>
      <ErrorBanner message={error || status.error} />
      {!offer && !status.error && <p role="status">Reading firmware status…</p>}
      {offer && (
        <>
          <p>
            Last reported firmware <strong>{offer.current_version}</strong>
          </p>
          <p role="status">{statusLabels[offer.state]}</p>
          {offer.reason && <p>{offer.reason}</p>}
          {pending && offer.expires_at && <p>Offer expires {dateLabel(offer.expires_at)}.</p>}
          {offer.state === 'reported' && (
            <p>
              Withdrawing now stops future offers. The brewer may already be installing this update.
            </p>
          )}
          {available && (
            <>
              <p>
                At its next check-in, this Z can download PicoBrew factory firmware{' '}
                {offer.target_version} and restart. The Hub and brewer need access to PicoBrew’s
                download server. Keep the module powered throughout the update.
              </p>
              <p>
                To restore this exact {offer.current_version} installation later, make a verified
                USB backup first. This wireless update creates no backup. Once the brewer fetches
                the update, withdrawing the offer cannot stop installation.
              </p>
              <label className="checkbox-row">
                <input
                  type="checkbox"
                  checked={acknowledged}
                  disabled={busy}
                  onChange={(e) => acknowledge(e.target.checked)}
                />
                <span>I checked that {machine.name} is idle and ready to update.</span>
              </label>
            </>
          )}
        </>
      )}
      <Button variant="ghost" disabled={busy || status.loading} onClick={status.reload}>
        <RefreshCw size={15} /> Refresh status
      </Button>
      <Button variant="secondary" disabled={busy} onClick={() => setFactoryFiles(true)}>
        Factory firmware files
      </Button>
      <section>
        <h3>Using factory 0.0.119?</h3>
        <p>
          Once the dial shows 0.0.119, connect to Program Maker at the module’s LAN address. You can
          do this before its next factory check-in.
        </p>
        <Button variant="secondary" disabled={busy} onClick={onDirect}>
          Connect via Program Maker
        </Button>
      </section>
    </Modal>
  )
}
