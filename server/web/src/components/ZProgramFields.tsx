import { useRef, useState } from 'react'
import { ArrowDown, ArrowUp, Plus, Trash2 } from 'lucide-react'
import { useHub } from '../context'
import { activeZStep, extendedZLabelBytes, sampleZProgram, stockZLabelBytes } from '../lib/zProgram'
import { routeLabel } from '../lib/programs'
import type { Unit, ZProgram, ZProgramStep } from '../types'
import { Button, Confirm, Field, IconButton, SectionHeading } from './ui'

interface StepText {
  hold?: string
  drain?: string
  temperature?: { text: string; unit: Unit }
}
export type ZProgramText = StepText[]

export function isZProgramText(value: unknown): value is ZProgramText {
  return (
    Array.isArray(value) &&
    value.every(
      (row) =>
        row !== null &&
        typeof row === 'object' &&
        !Array.isArray(row) &&
        (row.hold === undefined || typeof row.hold === 'string') &&
        (row.drain === undefined || typeof row.drain === 'string') &&
        (row.temperature === undefined ||
          (typeof row.temperature?.text === 'string' &&
            (row.temperature.unit === 'C' || row.temperature.unit === 'F')))
    )
  )
}

function durationSeconds(text: string, max: number) {
  const match = /^(\d{1,4})(?::([0-5]\d))?$/.exec(text)
  const seconds = match ? Number(match[1]) * 60 + Number(match[2] || 0) : NaN
  return seconds <= max * 60 ? seconds : NaN
}

function DurationInput({
  label,
  seconds,
  max,
  text,
  change,
}: {
  label: string
  seconds: number
  max: number
  text?: string
  change: (text: string | undefined, seconds: number) => void
}) {
  const formatted = Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0')
  const invalid = text !== undefined && !Number.isFinite(durationSeconds(text, max))
  return (
    <Field label={label}>
      <input
        required
        placeholder="0:00"
        value={text ?? formatted}
        ref={(input) => {
          input?.setCustomValidity(
            invalid ? `Enter up to ${max} minutes, using minutes or minutes:seconds.` : ''
          )
        }}
        onBlur={() => {
          if (text !== undefined && !invalid) change(undefined, seconds)
        }}
        onChange={(e) => {
          const value = e.target.value
          const parsed = durationSeconds(value, max)
          change(value, Number.isFinite(parsed) ? parsed : seconds)
        }}
      />
    </Field>
  )
}

function enteredTemperature(text: string, unit: Unit) {
  if (text === '') return null
  if (!/^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(text)) return NaN
  const number = Number(text)
  if (number < (unit === 'C' ? -29 : -20.2) || number > (unit === 'C' ? 98 : 208.4)) return NaN
  return unit === 'C' ? number : Number(((number - 32) / 1.8).toFixed(10))
}

function TemperatureInput({
  celsius,
  unit,
  text,
  recoverable,
  change,
}: {
  celsius: number | null
  unit: Unit
  text?: StepText['temperature']
  recoverable: boolean
  change: (text: StepText['temperature'], temperature: number | null) => void
}) {
  const invalid = !!text && Number.isNaN(enteredTemperature(text.text, text.unit))
  // An incomplete temperature retains its entered unit if the Hub preference changes.
  const displayUnit = invalid ? text.unit : unit
  const display = celsius === null ? NaN : displayUnit === 'C' ? celsius : celsius * 1.8 + 32
  const raw = text?.unit === displayUnit ? text.text : undefined
  const min = displayUnit === 'C' ? -29 : -20.2
  const max = displayUnit === 'C' ? 98 : 208.4
  return (
    <Field
      label={`Target (°${displayUnit})`}
      hint={celsius !== null && celsius <= 0 ? 'Heating is off for this step.' : undefined}
    >
      <input
        placeholder="Unheated"
        type={recoverable ? 'text' : 'number'}
        inputMode="decimal"
        step="any"
        min={min}
        max={max}
        value={raw ?? (Number.isFinite(display) ? Number(display.toFixed(6)) : '')}
        ref={(input) => {
          input?.setCustomValidity(
            invalid
              ? `Enter a target from ${min} to ${max} °${displayUnit}, or leave it blank.`
              : ''
          )
        }}
        onBlur={() => {
          if (text && !invalid) change(undefined, celsius)
        }}
        onChange={(e) => {
          const value = e.target.value
          const parsed = enteredTemperature(value, displayUnit)
          change({ text: value, unit: displayUnit }, Number.isNaN(parsed) ? celsius : parsed)
        }}
      />
    </Field>
  )
}

export function ZProgramFields({
  program,
  update,
  confirmSample,
  inputText,
  onInputTextChange,
  machineStepLimit,
  machineLabelLimit,
}: {
  program: ZProgram
  update: (next: ZProgram) => void
  confirmSample: boolean
  inputText?: ZProgramText
  onInputTextChange?: (text: ZProgramText) => void
  machineStepLimit?: number
  machineLabelLimit?: number
}) {
  const hub = useHub()
  const [localText, setLocalText] = useState<ZProgramText>([])
  const [askSample, setAskSample] = useState(false)
  const text = inputText ?? localText
  const setText = onInputTextChange ?? setLocalText
  function rows() {
    return program.Steps.map((_, i) => text[i] ?? {})
  }
  function changeText(i: number, patch: StepText) {
    const next = rows()
    next[i] = { ...next[i], ...patch }
    setText(next)
  }
  const libraryStepLimit =
    hub.profiles.find((profile) => profile.id === 'z')?.z_program_max_steps ?? 15
  const stepLimit = Math.min(libraryStepLimit, machineStepLimit ?? libraryStepLimit)
  const labelLimit = machineLabelLimit ?? extendedZLabelBytes
  const labelPattern = `[ -~]{1,${labelLimit}}`
  const needsExtendedLabels =
    program.Name.length > stockZLabelBytes ||
    program.Steps.some((s) => s.Name.length > stockZLabelBytes)
  const savedUnit = program.IsMetric === undefined ? '' : program.IsMetric ? 'C' : 'F'
  const unit = savedUnit || hub.unit
  const stepKeys = useRef(program.Steps.map((_, i) => i))
  const nextKey = useRef(stepKeys.current.length)
  // Restoring an externally supplied draft can change the number of rows.
  while (stepKeys.current.length < program.Steps.length) stepKeys.current.push(nextKey.current++)
  function changeStep(i: number, step: ZProgramStep) {
    update({ ...program, Steps: program.Steps.map((s, n) => (n === i ? step : s)) })
  }
  function move(i: number, j: number) {
    const steps = program.Steps.slice()
    const nextText = rows()
    ;[nextText[i], nextText[j]] = [nextText[j], nextText[i]]
    setText(nextText)
    ;[steps[i], steps[j]] = [steps[j], steps[i]]
    ;[stepKeys.current[i], stepKeys.current[j]] = [stepKeys.current[j], stepKeys.current[i]]
    update({ ...program, Steps: steps })
  }
  function loadSample() {
    const example = sampleZProgram()
    stepKeys.current = example.Steps.map(() => nextKey.current++)
    setText([])
    setAskSample(false)
    update(example)
  }
  return (
    <>
      <section className="panel">
        <SectionHeading
          title="Program settings"
          actions={
            <Button
              variant="secondary"
              type="button"
              onClick={() => (confirmSample ? setAskSample(true) : loadSample())}
            >
              Load sample
            </Button>
          }
        />
        <div className="form-grid">
          <Field label="Program name">
            <input
              required
              maxLength={labelLimit}
              pattern={labelPattern}
              value={program.Name}
              onChange={(e) => update({ ...program, Name: e.target.value })}
            />
          </Field>
          <Field label="Temperature units">
            <select
              value={savedUnit}
              onChange={(e) => {
                const next = { ...program }
                if (e.target.value) next.IsMetric = e.target.value === 'C'
                else delete next.IsMetric
                update(next)
              }}
            >
              <option value="">Use Hub preference (°{hub.unit})</option>
              <option value="C">Celsius (°C)</option>
              <option value="F">Fahrenheit (°F)</option>
            </select>
          </Field>
        </div>
        {machineLabelLimit === undefined && needsExtendedLabels && (
          <p className="help-text">
            Names longer than 20 characters require Z firmware that supports extended labels.
          </p>
        )}
        <label className="checkbox-row">
          <input
            type="checkbox"
            checked={program.IsBeer}
            onChange={(e) => update({ ...program, IsBeer: e.target.checked })}
          />
          Show beer setup instructions on the Z
        </label>
        <label className="checkbox-row">
          <input
            type="checkbox"
            checked={program.UsePicoPakMode}
            onChange={(e) => update({ ...program, UsePicoPakMode: e.target.checked })}
          />
          Use PicoPak adjunct compartments
        </label>
      </section>
      <section className="panel">
        <SectionHeading
          title="Program steps"
          description="Enter times as minutes or minutes:seconds. A zero hold advances when the target is reached."
        />
        {program.Steps.map((s, i) => (
          <div className="recipe-step" key={stepKeys.current[i]}>
            <span className="step-number">{i + 1}</span>
            <div className="step-fields">
              <div className="form-grid">
                <Field label="Step name">
                  <input
                    required
                    maxLength={labelLimit}
                    pattern={labelPattern}
                    value={s.Name}
                    onChange={(e) => changeStep(i, { ...s, Name: e.target.value })}
                  />
                </Field>
                <Field label="Step type">
                  <select
                    value={s.StepType}
                    onChange={(e) => {
                      const nextText = rows()
                      nextText[i] = {}
                      setText(nextText)
                      changeStep(
                        i,
                        e.target.value === '2' ? { Name: s.Name, StepType: 2 } : activeZStep(s.Name)
                      )
                    }}
                  >
                    <option value="1">Active step</option>
                    <option value="2">Pause for operator</option>
                  </select>
                </Field>
              </div>
              {s.StepType === 1 ? (
                <div className="form-grid">
                  <Field label="Flow path">
                    <select
                      value={s.Location}
                      onChange={(e) => changeStep(i, { ...s, Location: Number(e.target.value) })}
                    >
                      {[1, 2, 3, 4, 5, 6].map((n) => (
                        <option key={n} value={n}>
                          {routeLabel(n, 'z')}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <TemperatureInput
                    celsius={s.Temp}
                    unit={unit}
                    text={text[i]?.temperature}
                    recoverable={inputText !== undefined}
                    change={(temperature, Temp) => {
                      changeText(i, { temperature })
                      changeStep(i, { ...s, Temp })
                    }}
                  />
                  <DurationInput
                    label="Hold (min:sec)"
                    max={1440}
                    seconds={s.Time}
                    text={text[i]?.hold}
                    change={(hold, Time) => {
                      changeText(i, { hold })
                      changeStep(i, { ...s, Time })
                    }}
                  />
                  <DurationInput
                    label="Drain (min:sec)"
                    max={120}
                    seconds={s.Drain}
                    text={text[i]?.drain}
                    change={(drain, Drain) => {
                      changeText(i, { drain })
                      changeStep(i, { ...s, Drain })
                    }}
                  />
                </div>
              ) : (
                <p className="help-text">The Z waits here until the operator continues.</p>
              )}
            </div>
            <div className="step-actions">
              <IconButton
                type="button"
                label={`Move step ${i + 1} up`}
                disabled={!i}
                onClick={() => move(i, i - 1)}
              >
                <ArrowUp size={16} />
              </IconButton>
              <IconButton
                type="button"
                label={`Move step ${i + 1} down`}
                disabled={i + 1 === program.Steps.length}
                onClick={() => move(i, i + 1)}
              >
                <ArrowDown size={16} />
              </IconButton>
              <IconButton
                type="button"
                label={`Remove step ${i + 1}`}
                disabled={program.Steps.length === 1}
                onClick={() => {
                  setText(rows().filter((_, index) => index !== i))
                  stepKeys.current.splice(i, 1)
                  update({ ...program, Steps: program.Steps.filter((_, n) => n !== i) })
                }}
              >
                <Trash2 size={16} />
              </IconButton>
            </div>
          </div>
        ))}
        <Button
          variant="secondary"
          type="button"
          disabled={program.Steps.length >= stepLimit}
          onClick={() => {
            stepKeys.current.push(nextKey.current++)
            update({ ...program, Steps: [...program.Steps, activeZStep('New step', 1, 0, 0)] })
          }}
        >
          <Plus size={16} />
          Add step
        </Button>
        {program.Steps.length >= stepLimit && (
          <span className="help-text"> Step limit reached ({stepLimit}).</span>
        )}
      </section>
      {askSample && (
        <Confirm
          title="Replace this program with the sample?"
          description="This replaces the steps and settings in the editor."
          label="Load sample"
          onClose={() => setAskSample(false)}
          onConfirm={loadSample}
        />
      )}
    </>
  )
}
