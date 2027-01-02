import type { MachineRecipe, Recipe, ZProgram } from '../types'

type NativeDraft = { recipe: Recipe; tags: string }

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function optionalNumber(value: unknown) {
  return value === undefined || Number.isFinite(value)
}

function isZProgram(value: unknown): value is ZProgram {
  return (
    isObject(value) &&
    typeof value.Name === 'string' &&
    typeof value.IsBeer === 'boolean' &&
    typeof value.UsePicoPakMode === 'boolean' &&
    (value.IsMetric === undefined || typeof value.IsMetric === 'boolean') &&
    Array.isArray(value.Steps) &&
    value.Steps.every(
      (step) =>
        isObject(step) &&
        typeof step.Name === 'string' &&
        ((step.StepType === 2 && optionalNumber(step.Time)) ||
          (step.StepType === 1 &&
            Number.isFinite(step.Location) &&
            Number.isFinite(step.Time) &&
            Number.isFinite(step.Drain) &&
            (step.Temp === null || Number.isFinite(step.Temp))))
    )
  )
}

export function isMachineProgram(value: unknown): value is MachineRecipe {
  if (!isObject(value) || typeof value.name !== 'string' || typeof value.id !== 'string')
    return false
  const z = value.z_program
  const pak = value.z_pak
  const cloud = value.z_cloud
  if (z != null && !isZProgram(z)) return false
  if (
    pak != null &&
    (!isObject(pak) ||
      ![pak.recipe_id, pak.beer_id, pak.abv, pak.ibu].every(Number.isFinite) ||
      ![pak.selected_abv, pak.selected_ibu].every(optionalNumber) ||
      !Array.isArray(pak.step_options) ||
      !pak.step_options.every(
        (option) =>
          isObject(option) &&
          Number.isFinite(option.action) &&
          optionalNumber(option.min_time) &&
          optionalNumber(option.max_time)
      ))
  )
    return false
  if (
    cloud != null &&
    (!isObject(cloud) ||
      !Number.isFinite(cloud.start_water_ml) ||
      typeof cloud.is_beer !== 'boolean')
  )
    return false
  // The Hub can serialize an unused Go slice as null for a Z Program Maker record.
  if (value.steps === null && z != null) return true
  return (
    Array.isArray(value.steps) &&
    value.steps.every(
      (step) =>
        isObject(step) &&
        typeof step.name === 'string' &&
        [step.location, step.target_f, step.minutes, step.drain_minutes].every(Number.isFinite)
    )
  )
}

function isProgramRecipe(value: unknown): value is Recipe {
  return (
    isObject(value) &&
    typeof value.id === 'string' &&
    typeof value.name === 'string' &&
    isMachineProgram(value.native_program) &&
    (!value.fermentation ||
      (Array.isArray(value.fermentation) && value.fermentation.every(isObject))) &&
    (!value.tags ||
      (Array.isArray(value.tags) && value.tags.every((tag) => typeof tag === 'string')))
  )
}

export function isNativeDraft(value: unknown): value is NativeDraft {
  return (
    isObject(value) &&
    typeof value.tags === 'string' &&
    isProgramRecipe(value.recipe) &&
    !value.recipe.native_program?.z_program
  )
}

export function isZProgramRecipe(value: unknown): value is Recipe {
  return isProgramRecipe(value) && !!value.native_program?.z_program
}

export function programRecord(initial: Recipe, draftRecord?: string) {
  if (initial.id) return '/recipes/' + encodeURIComponent(initial.id)
  if (draftRecord?.startsWith('/recipes/')) return draftRecord
  return location.hash.slice(1)
}
