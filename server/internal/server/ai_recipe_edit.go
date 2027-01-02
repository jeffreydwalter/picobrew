package server

import (
	"strings"
	"time"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/ai"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/recipe"
)

func localRecipeEditSource(input ai.Request, data map[string]any) *domain.Recipe {
	if input.Mode != "recipe" || input.RecipeID == "" && input.CatalogID == "" {
		return nil
	}
	var source *domain.Recipe
	switch v := data["recipe"].(type) {
	case domain.Recipe: // Saved library recipe.
		source = &v
	case *domain.Recipe: // Catalog recipe.
		source = v
	}
	if source == nil || recipe.IsNative(*source) || len(source.Ingredients) == 0 {
		return nil
	}
	return source
}

// The strict local recipe schema only represents a subset of a library
// recipe. A new draft based on that recipe keeps its other planning data.
func restoreLocalRecipeFields(draft *domain.Recipe, source domain.Recipe) {
	draft.ID, draft.Revision = "", 0
	draft.CreatedAt, draft.UpdatedAt = time.Time{}, time.Time{}
	draft.Kind, draft.Provenance = source.Kind, source.Provenance
	if draft.SourceModel == "" {
		draft.SourceModel = source.SourceModel
	}
	draft.Type, draft.Water = source.Type, source.Water
	draft.Fermentation, draft.Carbonation = source.Fermentation, source.Carbonation
	sameBatch := draft.BatchLiters == source.BatchLiters
	sameModel := draft.SourceModel == source.SourceModel
	draft.EstimatedYield = sameBatch && source.EstimatedYield
	if boilDuration(source.Steps) == boilDuration(draft.Steps) {
		draft.BoilMinutes = source.BoilMinutes
		if sameBatch && sameModel && draft.BoilLiters == 0 {
			draft.BoilLiters = source.BoilLiters
		}
	}

	originals := uniqueRecipeIngredients(source.Ingredients)
	edited := uniqueRecipeIngredients(draft.Ingredients)
	for key, item := range edited {
		old := originals[key]
		if old == nil || item == nil {
			continue
		}
		item.Type, item.Form, item.Attenuation = old.Type, old.Form, old.Attenuation
		item.Yield, item.Color = old.Yield, old.Color
		if item.Kind == "hop" {
			continue
		}
		if item.Use == "" {
			item.Use = old.Use
		}
		// A change of stage makes source timing and slot routing obsolete.
		if item.Kind != "water" && strings.EqualFold(item.Use, old.Use) {
			item.Minutes, item.SlotAddition = old.Minutes, old.SlotAddition
		}
	}
	// Keep routing only if the same stages still occur in the same order.
	if sameModel && sameRecipeStages(draft.Steps, source.Steps) {
		for i, old := range source.Steps {
			step := &draft.Steps[i]
			step.Location, step.DrainMinutes, step.Type = old.Location, old.DrainMinutes, old.Type
			step.InfuseLiters, step.RampMinutes = old.InfuseLiters, old.RampMinutes
		}
	}
}

func boilDuration(steps []domain.RecipeStep) int {
	minutes := 0
	for _, step := range steps {
		if step.Kind == "boil" || step.Kind == "hop" {
			minutes += step.Minutes
		}
	}
	return minutes
}

func sameRecipeStages(a, b []domain.RecipeStep) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(a[i].Name, b[i].Name) || a[i].Kind != b[i].Kind {
			return false
		}
	}
	return true
}

func uniqueRecipeIngredients(items []domain.Ingredient) map[[2]string]*domain.Ingredient {
	unique := make(map[[2]string]*domain.Ingredient, len(items))
	for i, item := range items {
		key := [2]string{item.Kind, strings.ToLower(strings.TrimSpace(item.Name))}
		if _, found := unique[key]; found {
			unique[key] = nil // Same ingredient can have independent timed additions.
		} else {
			unique[key] = &items[i]
		}
	}
	return unique
}
