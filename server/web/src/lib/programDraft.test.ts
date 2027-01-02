import { describe, expect, it } from 'vitest'
import { isMachineProgram, isNativeDraft, isZProgramRecipe } from './programDraft'
import { newZRecipe } from './zProgram'

describe('authoring program recovery', () => {
  const pico = {
    id: 'converted',
    name: 'Pico program',
    steps: [{ name: 'Mash', location: 2, target_f: 152, minutes: 60, drain_minutes: 2 }],
  }

  it('retains raw tags, Pico program fields and realistic adapter settings', () => {
    const program = {
      ...pico,
      z_pak: { recipe_id: 1, beer_id: 2, abv: 4, ibu: 5, step_options: [{ action: 0 }] },
    }
    expect(
      isNativeDraft({
        recipe: { id: 'a', name: 'Native', native_program: program },
        tags: 'raw,  ',
      })
    ).toBe(true)
    expect(
      isMachineProgram({ ...program, z_pak: { ...program.z_pak, step_options: [null] } })
    ).toBe(false)
    expect(isMachineProgram({ ...pico, steps: [null] })).toBe(false)
  })

  it('restores dedicated Z programs with a null Go steps slice', () => {
    const recipe = newZRecipe('Z program')
    const program = { ...recipe.native_program!, steps: null }
    expect(isMachineProgram(program)).toBe(true)
    expect(isZProgramRecipe({ ...recipe, native_program: program })).toBe(true)
    expect(isNativeDraft({ recipe, tags: '' })).toBe(false)
    expect(isMachineProgram({ ...pico, steps: null })).toBe(false)
    expect(
      isZProgramRecipe({
        ...recipe,
        native_program: {
          ...program,
          z_program: { ...program.z_program, Steps: [null] },
        },
      })
    ).toBe(false)
  })
})
