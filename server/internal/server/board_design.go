package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/ai"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/store"
)

// boardDesign is the whole template the brew assistant can change. Every value
// is a fixed choice or a color, so a design cannot add words, markup, scripts or
// outside links to the guest board.
type boardDesign struct {
	Layout     string      `json:"layout"`
	Font       string      `json:"font"`
	TextSize   string      `json:"text_size"`
	TapNumbers string      `json:"tap_numbers"`
	Borders    string      `json:"borders"`
	Pattern    string      `json:"pattern"`
	Colors     boardColors `json:"colors"`
	Hidden     []string    `json:"hidden"`
}
type boardColors struct {
	Background string `json:"background"`
	Surface    string `json:"surface"`
	Text       string `json:"text"`
	Muted      string `json:"muted"`
	Accent     string `json:"accent"`
	Line       string `json:"line"`
}

var (
	boardChoices = map[string][]string{
		"layout":      {"list", "cards", "centered"},
		"font":        {"sans", "serif", "condensed", "handwritten", "monospace"},
		"text_size":   {"small", "medium", "large"},
		"tap_numbers": {"plain", "circle", "block"},
		"borders":     {"none", "line", "double", "dashed"},
		"pattern":     {"none", "dots", "grid", "stripes"},
		"hidden":      {"brewery", "style", "description", "abv", "ibu"},
	}
	boardColor = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

const (
	boardTextContrast   = 4.5
	boardAccentContrast = 3
	// Keep in step with --board-mark in taps.scss.
	boardPatternStrength = 0.3
	// The assistant is asked for one or two sentences.
	boardReplyLength = 500
)

// standardBoardDesign gives the assistant the standard look to change.
func standardBoardDesign() boardDesign {
	return boardDesign{
		Layout: "list", Font: "sans", TextSize: "medium", TapNumbers: "plain", Borders: "line", Pattern: "none", Hidden: []string{},
		Colors: boardColors{Background: "#f6f4ee", Surface: "#fffefb", Text: "#292c25", Muted: "#646c5f", Accent: "#995936", Line: "#dedfd4"},
	}
}

func (c *boardColors) all() []*string {
	return []*string{&c.Background, &c.Surface, &c.Text, &c.Muted, &c.Accent, &c.Line}
}

// check reports the first value outside the template.
func (d *boardDesign) check() string {
	if d.Layout == "" {
		return "Include a complete board design with its layout and other settings"
	}
	for _, item := range []struct{ field, value string }{
		{"layout", d.Layout}, {"font", d.Font}, {"text_size", d.TextSize},
		{"tap_numbers", d.TapNumbers}, {"borders", d.Borders}, {"pattern", d.Pattern},
	} {
		if !slices.Contains(boardChoices[item.field], item.value) {
			return "Choose " + item.field + " from " + strings.Join(boardChoices[item.field], ", ")
		}
	}
	if d.Hidden == nil {
		d.Hidden = []string{}
	}
	slices.Sort(d.Hidden)
	d.Hidden = slices.Compact(d.Hidden)
	for _, field := range d.Hidden {
		if !slices.Contains(boardChoices["hidden"], field) {
			return "Choose hidden from " + strings.Join(boardChoices["hidden"], ", ")
		}
	}
	for _, color := range d.Colors.all() {
		*color = strings.ToLower(strings.TrimSpace(*color))
		if !boardColor.MatchString(*color) {
			return "Enter each color as # and six digits, such as #1b211d"
		}
	}
	return ""
}

// backs lists the colors text sits on. Outside the cards layout it also crosses
// the background pattern, which the board draws with boardPatternStrength.
func (d *boardDesign) backs() []string {
	backs := []string{d.Colors.Background, d.Colors.Surface}
	if d.Pattern != "none" {
		backs = append(backs, mixColor(d.Colors.Background, d.Colors.Line, boardPatternStrength))
	}
	return backs
}

func (d *boardDesign) readable() bool {
	return contrast(d.Colors.Text, d.backs()...) >= boardTextContrast &&
		contrast(d.Colors.Muted, d.backs()...) >= boardTextContrast &&
		contrast(d.Colors.Accent, d.backs()...) >= boardAccentContrast
}

// makeReadable moves text colors toward black or white until guests can read
// them. It reports whether anything changed.
func (d *boardDesign) makeReadable() bool {
	c := &d.Colors
	before, pattern := *c, d.Pattern
	black, white := "#000000", "#ffffff"
	if max(contrast(black, d.backs()...), contrast(white, d.backs()...)) < boardTextContrast {
		// No one text color works on all of them.
		c.Surface, d.Pattern = c.Background, "none"
	}
	backs := d.backs()
	end := black
	if contrast(white, backs...) > contrast(black, backs...) {
		end = white
	}
	for _, item := range []struct {
		color *string
		ratio float64
	}{{&c.Text, boardTextContrast}, {&c.Muted, boardTextContrast}, {&c.Accent, boardAccentContrast}} {
		original := *item.color
		for step := 1; step <= 20 && contrast(*item.color, backs...) < item.ratio; step++ {
			*item.color = mixColor(original, end, float64(step)/20)
		}
	}
	return *c != before || d.Pattern != pattern
}

func colorParts(color string) [3]float64 {
	value, _ := strconv.ParseUint(strings.TrimPrefix(color, "#"), 16, 32)
	return [3]float64{float64(value >> 16 & 255), float64(value >> 8 & 255), float64(value & 255)}
}
func mixColor(from, to string, amount float64) string {
	a, b := colorParts(from), colorParts(to)
	for i := range a {
		a[i] = math.Round(a[i] + (b[i]-a[i])*amount)
	}
	return fmt.Sprintf("#%02x%02x%02x", int(a[0]), int(a[1]), int(a[2]))
}

// contrast is the lowest WCAG 2 contrast ratio of color on any of backs.
func contrast(color string, backs ...string) float64 {
	luminance := func(color string) float64 {
		parts := colorParts(color)
		for i, v := range parts {
			v /= 255
			if v <= 0.04045 {
				parts[i] = v / 12.92
			} else {
				parts[i] = math.Pow((v+0.055)/1.055, 2.4)
			}
		}
		return 0.2126*parts[0] + 0.7152*parts[1] + 0.0722*parts[2]
	}
	lowest, a := 21.0, luminance(color)
	for _, back := range backs {
		b := luminance(back)
		lowest = min(lowest, (max(a, b)+0.05)/(min(a, b)+0.05))
	}
	return lowest
}

// saveBoardDesign publishes one design, or the standard look when it is null.
func (s *Server) saveBoardDesign(w http.ResponseWriter, r *http.Request) {
	// Omission leaves an incomplete design for validation. Only JSON null
	// clears the pointer and restores the standard look.
	in := BoardDesignInput{Design: &boardDesign{}}
	if !s.decode(w, r, &in) {
		return
	}
	if in.Design != nil {
		message := in.Design.check()
		if message == "" && !in.Design.readable() {
			message = "Guests could not read this text. Choose colors with more contrast"
		}
		if message != "" {
			s.fail(w, 422, "invalid_design", message)
			return
		}
	}
	s.tapMu.Lock()
	defer s.tapMu.Unlock()
	list, _, err := loadTapList(s.db)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if list.Taps == 0 {
		s.fail(w, 409, "no_taps", "Set up taps before designing the guest board")
		return
	}
	if in.Revision != list.Revision {
		s.storeError(w, store.ErrConflict)
		return
	}
	list.Design = in.Design
	expected := list.Revision
	list.Revision++
	if _, err := s.db.Put(tapListKind, tapListID, list, expected); err != nil {
		s.storeError(w, err)
		return
	}
	s.json(w, 200, list)
}

type BoardDesignInput struct {
	Design   *boardDesign `json:"design"`
	Revision int64        `json:"revision"`
}

// boardAIContext is all the assistant gets besides the request. Colors and
// layout do not need the beers, so they stay in the Hub.
func (s *Server) boardAIContext(base boardDesign) (map[string]any, error) {
	list, _, err := loadTapList(s.db)
	return map[string]any{"design": base, "taps": list.Taps, "choices": boardChoices}, err
}

// boardDraft reads the design the owner is changing.
func boardDraft(raw json.RawMessage) (boardDesign, error) {
	design := standardBoardDesign()
	if len(raw) == 0 || string(raw) == "null" {
		return design, nil
	}
	design = boardDesign{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&design); err != nil {
		return design, errors.New("send a complete guest board design")
	}
	if message := design.check(); message != "" {
		return design, errors.New(message)
	}
	return design, nil
}

// finishBoardDesign applies the assistant's changes to the current design.
// Anything it leaves out stays as it was, and no changes means no design.
func finishBoardDesign(result ai.Result, base boardDesign) (ai.Result, error) {
	design := base
	design.Hidden = slices.Clone(base.Hidden)
	value := bytes.TrimSpace(result.Design)
	if len(value) == 0 || value[0] != '{' || json.Unmarshal(value, &design) != nil || design.check() != "" {
		return ai.Result{}, ai.ErrNoDesign
	}
	if text := []rune(result.Text); len(text) > boardReplyLength {
		result.Text = strings.TrimSpace(string(text[:boardReplyLength])) + "…"
	}
	// Filling in the standard look with these values would not look the same.
	if reflect.DeepEqual(design, base) {
		result.Design = nil
		return result, nil
	}
	pattern := design.Pattern
	if design.makeReadable() {
		message := "The Hub adjusted some colors so guests can read the text."
		if design.Pattern != pattern {
			message = "The Hub adjusted some colors and removed the pattern so guests can read the text."
		}
		result.Limitations = append([]string{message}, result.Limitations...)
	}
	raw, err := json.Marshal(design)
	result.Design = raw
	return result, err
}
