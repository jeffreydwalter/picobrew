import { useState } from 'react'
import { Download, RefreshCw } from 'lucide-react'
import { useResource } from '../context'
import { api, errorMessage } from '../lib/api'
import { dateLabel } from '../lib/utils'
import { Button, ErrorBanner, Modal } from './ui'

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
  const [savedVersion, setSavedVersion] = useState('')
  const [error, setError] = useState('')
  const offer = status.data
  const pending = offer?.state === 'offered' || offer?.state === 'reported'
  const available = offer?.eligible && !pending && offer.current_version === '0.0.116'
  const imagePath = offer && '/stock-z-firmware-images/' + encodeURIComponent(offer.current_version)
  async function backup() {
    if (!offer || !imagePath || status.error || busy) return
    setBusy(true)
    setError('')
    try {
      await api(imagePath, { method: 'PUT' })
      setSavedVersion(offer.current_version)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }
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
                The Hub saves and verifies the original {offer.current_version} application before
                offering {offer.target_version}. At its next check-in, the Z can download the update
                and restart. Keep the module powered throughout the update.
              </p>
              <p>
                To preserve this module’s settings, calibration and other flash slots, make a full
                USB backup before updating. Withdrawing an offer cannot stop a download already
                underway.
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
      {offer &&
        (savedVersion === offer.current_version ? (
          <>
            <p role="status">Factory firmware {savedVersion} is backed up on the Hub.</p>
            <a className="button secondary" href={'/api/v1' + imagePath + '/download'} download>
              <Download size={16} /> Download backup
            </a>
          </>
        ) : (
          <Button
            variant="secondary"
            disabled={busy || !!status.error}
            onClick={() => void backup()}
          >
            Back up firmware
          </Button>
        ))}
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
