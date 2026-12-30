import { useState } from 'react'
import { Download } from 'lucide-react'
import { useResource } from '../context'
import { api, errorMessage } from '../lib/api'
import { Button, ErrorBanner, Field, Loading, Modal } from './ui'

type FactoryImage = {
  version: string
  file_name: string
  bytes: number
  sha256: string
  saved: boolean
}

const path = '/stock-z-firmware-images'

export function StockZFactoryImages({
  initialVersion,
  onClose,
}: {
  initialVersion?: string
  onClose: () => void
}) {
  const files = useResource<{ images: FactoryImage[] }>(path)
  const [version, setVersion] = useState(initialVersion || '')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const images = files.data?.images || []
  const image = images.find((item) => item.version === version) || images[0]
  const imagePath = image && path + '/' + encodeURIComponent(image.version)

  async function save() {
    if (!imagePath || image?.saved || saving) return
    setSaving(true)
    setError('')
    try {
      const saved = await api<FactoryImage>(imagePath, { method: 'PUT' })
      files.setData(
        (previous) =>
          previous && {
            images: previous.images.map((item) => (item.version === saved.version ? saved : item)),
          }
      )
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal title="Z factory firmware files" onClose={onClose}>
      <p>
        Save the original PicoBrew Z application in the Hub’s data directory. For a full backup that
        includes this module’s settings and calibration, use USB setup and recovery.
      </p>
      <ErrorBanner message={files.error} retry={files.reload} />
      <ErrorBanner message={error} />
      {files.loading && !files.data && <Loading label="Reading available versions…" />}
      {!files.loading && !files.error && !image && <p>No factory images are available.</p>}
      {image && (
        <>
          <Field label="Factory version">
            <select
              value={image.version}
              disabled={saving}
              onChange={(event) => {
                setVersion(event.target.value)
                setError('')
              }}
            >
              {images.map((item) => (
                <option key={item.version} value={item.version}>
                  {item.version}
                </option>
              ))}
            </select>
          </Field>
          {image.saved ? (
            <>
              <p role="status">
                <strong>{image.file_name}</strong> is saved on the Hub.
              </p>
              <a
                className="button secondary"
                href={'/api/v1' + imagePath + '/download'}
                download={image.file_name}
              >
                <Download size={16} /> Download copy
              </a>
              <p>
                You can save the download to a USB drive attached to the computer running this
                browser.
              </p>
            </>
          ) : (
            <Button disabled={saving} onClick={() => void save()}>
              {saving ? 'Saving…' : 'Save on Hub'}
            </Button>
          )}
        </>
      )}
    </Modal>
  )
}
