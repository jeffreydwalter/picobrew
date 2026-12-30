package recipe

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

// Step is one-based; a change without a step describes the recipe title.
type StockZLabelChange struct {
	Source string `json:"source"`
	Label  string `json:"label"`
	Step   int    `json:"step,omitempty"`
}

func stockZLabel(source string, limit int, fallback string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return ' '
		}
		return r
	}, source)
	ascii = strings.TrimSpace(ascii)
	if ascii == "" {
		return fallback
	}
	if len(ascii) <= limit {
		return ascii
	}
	// Prefer complete words when the next word would run off the dial.
	if cut := strings.LastIndexByte(ascii[:limit+1], ' '); cut > 0 {
		return strings.TrimSpace(ascii[:cut])
	}
	return ascii[:limit]
}

// Match the 0.0.119 Program Maker editor's 20-character fields. Generated
// cloud menu programs use the same step labels but allow a 31-byte title.
// Original machine programs keep their validated labels in either protocol.
func stockZDialProgram(plan domain.Adapted, titleLimit int) (domain.MachineRecipe, []StockZLabelChange) {
	program := *plan.MachineRecipe
	if IsNative(plan.Recipe) {
		return program, nil
	}
	program.Steps = slices.Clone(program.Steps)
	var changes []StockZLabelChange
	program.Name = stockZLabel(plan.Recipe.Name, titleLimit, "Recipe")
	if program.Name != plan.Recipe.Name {
		changes = append(changes, StockZLabelChange{Source: plan.Recipe.Name, Label: program.Name})
	}
	// Reserve labels that fit as written. Shortening an earlier long name
	// must not take a later step's original label.
	used := make(map[string]bool, len(program.Steps))
	sources := make([]string, len(program.Steps))
	for i, step := range program.Steps {
		name := step.Name
		if len(plan.Recipe.Steps) == len(program.Steps) {
			name = plan.Recipe.Steps[i].Name
		}
		sources[i] = name
		if name == stockZLabel(name, 20, "") {
			used[strings.ToLower(name)] = true
		}
	}
	for i, source := range sources {
		label := stockZLabel(source, 20, fmt.Sprintf("Step %d", i+1))
		if label != source {
			switch strings.ToLower(strings.TrimSpace(source)) {
			case "single step infusion mash":
				label = "Mash"
			case "ingredient extraction":
				label = "Extract ingredients"
			case "hydrolysis/extraction":
				label = "Hydrolysis/Extract"
			}
			base := label
			for n := 2; used[strings.ToLower(label)]; n++ {
				suffix := fmt.Sprintf(" %d", n)
				label = stockZLabel(base, 20-len(suffix), "Step") + suffix
			}
			used[strings.ToLower(label)] = true
			changes = append(changes, StockZLabelChange{Source: source, Label: label, Step: i + 1})
		}
		program.Steps[i].Name = label
	}
	return program, changes
}
