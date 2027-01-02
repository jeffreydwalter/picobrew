package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/store"
)

const (
	tapListKind = "tap-list"
	tapListID   = "main"
	kegKind     = "keg"
	maxTaps     = 24
)

var kegIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// tapList holds the owner's setup. A keg records the tap it is on, so what is
// pouring has one source.
type tapList struct {
	Name       string `json:"name"`
	Taps       int    `json:"taps"`
	GuestBoard bool   `json:"guest_board"`
	// Design is nil for the standard look.
	Design   *boardDesign `json:"design,omitempty"`
	Revision int64        `json:"revision"`
}

// kegBeer holds the owner's beer details. Unknown measurements stay null.
type kegBeer struct {
	Name        string   `json:"name"`
	Brewery     string   `json:"brewery"`
	Style       string   `json:"style"`
	Description string   `json:"description"`
	ABV         *float64 `json:"abv"`
	IBU         *float64 `json:"ibu"`
}
type kegDetails struct {
	kegBeer
	Label    string   `json:"label"`
	State    string   `json:"state"`
	Liters   *float64 `json:"liters"`
	FilledOn string   `json:"filled_on"`
	Notes    string   `json:"notes"`
	Revision int64    `json:"revision"`
}
type keg struct {
	kegDetails
	ID         string     `json:"id"`
	BrewID     string     `json:"brew_id,omitempty"`
	Tap        int        `json:"tap,omitempty"`
	TappedAt   *time.Time `json:"tapped_at"`
	FinishedAt *time.Time `json:"finished_at"`
	CreatedAt  time.Time  `json:"created_at"`
}
type tapListView struct {
	tapList
	Kegs []keg `json:"kegs"`
}
type tapBoardEntry struct {
	Tap      int        `json:"tap"`
	Beer     *guestBeer `json:"beer"`
	TappedAt *time.Time `json:"tapped_at"`
}

// Hidden fields are absent. For measurements the outer pointer controls
// visibility, while a nil inner pointer records a visible but unknown value.
type guestBeer struct {
	Name        string    `json:"name"`
	Brewery     *string   `json:"brewery,omitempty"`
	Style       *string   `json:"style,omitempty"`
	Description *string   `json:"description,omitempty"`
	ABV         **float64 `json:"abv,omitempty"`
	IBU         **float64 `json:"ibu,omitempty"`
}

func (b *kegBeer) forGuests(design *boardDesign) *guestBeer {
	beer := &guestBeer{Name: b.Name, Brewery: &b.Brewery, Style: &b.Style, Description: &b.Description, ABV: &b.ABV, IBU: &b.IBU}
	if design != nil {
		for _, field := range design.Hidden {
			switch field {
			case "brewery":
				beer.Brewery = nil
			case "style":
				beer.Style = nil
			case "description":
				beer.Description = nil
			case "abv":
				beer.ABV = nil
			case "ibu":
				beer.IBU = nil
			}
		}
	}
	return beer
}

type tapBoard struct {
	Name   string          `json:"name"`
	Demo   bool            `json:"demo"`
	Design *boardDesign    `json:"design,omitempty"`
	Taps   []tapBoardEntry `json:"taps"`
}

type tapRecordReader interface {
	Get(kind, id string, dst any) (int64, error)
	List(kind string) ([]json.RawMessage, error)
}

func loadTapList(records tapRecordReader) (tapList, []keg, error) {
	var list tapList
	if _, err := records.Get(tapListKind, tapListID, &list); err != nil && !errors.Is(err, store.ErrNotFound) {
		return list, nil, err
	}
	kegs, err := decodeRecords[keg](records.List(kegKind))
	slices.SortStableFunc(kegs, func(a, b keg) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return list, kegs, err
}
func kegOnTap(kegs []keg, tap int) *keg {
	for i := range kegs {
		if kegs[i].Tap == tap {
			return &kegs[i]
		}
	}
	return nil
}

func (s *Server) tapList(w http.ResponseWriter, r *http.Request) {
	s.tapMu.Lock()
	defer s.tapMu.Unlock()
	list, kegs, err := loadTapList(s.db)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if r.Method == http.MethodGet {
		s.json(w, 200, tapListView{list, kegs})
		return
	}
	var in tapList
	if !s.decode(w, r, &in) {
		return
	}
	if in.Revision != list.Revision {
		s.storeError(w, store.ErrConflict)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !validText(in.Name, 80) || in.Taps < 1 || in.Taps > maxTaps {
		s.fail(w, 422, "invalid_tap_list", "Choose 1 to 24 taps and a name of up to 80 characters")
		return
	}
	for _, k := range kegs {
		if k.Tap > in.Taps {
			s.fail(w, 409, "tap_in_use", "Take the keg off tap "+strconv.Itoa(k.Tap)+" first")
			return
		}
	}
	// The design changes only through saveBoardDesign.
	in.Design = list.Design
	expected := in.Revision
	in.Revision++
	if _, err := s.db.Put(tapListKind, tapListID, in, expected); err != nil {
		s.storeError(w, err)
		return
	}
	s.json(w, 200, in)
}

// changeTap puts a ready keg on one tap, takes the current keg off, or both.
func (s *Server) changeTap(w http.ResponseWriter, r *http.Request) {
	var in TapChangeInput
	if !s.decode(w, r, &in) {
		return
	}
	s.tapMu.Lock()
	defer s.tapMu.Unlock()
	list, kegs, err := loadTapList(s.db)
	if err != nil {
		s.storeError(w, err)
		return
	}
	tap, err := strconv.Atoi(chi.URLParam(r, "tap"))
	if err != nil || tap < 1 || tap > list.Taps {
		s.fail(w, 404, "not_found", "This tap is not set up")
		return
	}
	now := time.Now().UTC()
	current := kegOnTap(kegs, tap)
	currentID := ""
	var currentRevision int64
	if current != nil {
		currentID, currentRevision = current.ID, current.Revision
	}
	if in.CurrentKegID != currentID || in.CurrentKegRevision != currentRevision {
		s.fail(w, 409, "tap_changed", "The keg on this tap changed. Review it and try again")
		return
	}
	if in.KegID == currentID {
		s.fail(w, 422, "invalid_tap_change", "Choose a different keg for this tap")
		return
	}
	var writes []store.RecordWrite
	if current != nil {
		current.Tap = 0
		switch in.CurrentKeg {
		case "ready":
			current.State = "ready"
		case "finished":
			current.State, current.FinishedAt = "finished", &now
		default:
			s.fail(w, 422, "invalid_tap_change", "Choose whether the current keg is finished or ready to use again")
			return
		}
		writes = append(writes, current.write())
	}
	if in.KegID != "" {
		i := slices.IndexFunc(kegs, func(k keg) bool { return k.ID == in.KegID })
		if i < 0 {
			s.storeError(w, store.ErrNotFound)
			return
		}
		next := &kegs[i]
		if next.Revision != in.KegRevision {
			s.storeError(w, store.ErrConflict)
			return
		}
		if next.State != "ready" {
			s.fail(w, 409, "keg_not_ready", "Mark this keg ready before putting it on tap")
			return
		}
		next.State, next.Tap = "tapped", tap
		// A keg put back on keeps the day it was first tapped.
		if next.TappedAt == nil {
			next.TappedAt = &now
		}
		writes = append(writes, next.write())
	}
	if err := s.db.PutAll(writes...); err != nil {
		s.storeError(w, err)
		return
	}
	s.json(w, 200, tapListView{list, kegs})
}

type TapChangeInput struct {
	KegID              string `json:"keg_id"`
	KegRevision        int64  `json:"keg_revision,omitempty"`
	CurrentKegID       string `json:"current_keg_id"`
	CurrentKegRevision int64  `json:"current_keg_revision,omitempty"`
	CurrentKeg         string `json:"current_keg,omitempty"`
}
type KegInput struct {
	kegDetails
	// ID is chosen by the client so a repeated request cannot add a second keg.
	ID     string `json:"id,omitempty"`
	BrewID string `json:"brew_id,omitempty"`
}

func (k *keg) write() store.RecordWrite {
	expected := k.Revision
	k.Revision++
	return store.RecordWrite{Kind: kegKind, ID: k.ID, Value: *k, Expected: expected}
}
func validText(value string, limit int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= limit
}
func (k *kegDetails) validate() string {
	for _, value := range []*string{&k.Name, &k.Brewery, &k.Style, &k.Description, &k.Label, &k.Notes} {
		*value = strings.TrimSpace(*value)
	}
	switch {
	case k.Name == "":
		return "Enter a beer name"
	case !validText(k.Name, 80) || !validText(k.Brewery, 80) || !validText(k.Style, 80):
		return "Name, brewery and style can each be up to 80 characters"
	case !validText(k.Description, 280) || !validText(k.Notes, 2000):
		return "Description can be up to 280 characters and notes up to 2000"
	case !validText(k.Label, 20):
		return "Keg name or number can be up to 20 characters"
	case k.ABV != nil && (*k.ABV < 0 || *k.ABV > 30):
		return "ABV must be between 0 and 30"
	case k.IBU != nil && (*k.IBU < 0 || *k.IBU > 200):
		return "IBU must be between 0 and 200"
	case k.Liters != nil && (*k.Liters <= 0 || *k.Liters > 120):
		return "Keg size must be more than 0 and up to 120 liters"
	}
	if k.FilledOn != "" {
		if _, err := time.Parse(time.DateOnly, k.FilledOn); err != nil {
			return "Enter the filled date as YYYY-MM-DD"
		}
	}
	return ""
}

func (s *Server) saveKeg(w http.ResponseWriter, r *http.Request) {
	s.tapMu.Lock()
	defer s.tapMu.Unlock()
	id := chi.URLParam(r, "id")
	var k keg
	if id != "" {
		if _, err := s.db.Get(kegKind, id, &k); err != nil {
			s.storeError(w, err)
			return
		}
	}
	if r.Method == http.MethodDelete {
		revision, _ := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
		if revision != k.Revision {
			s.storeError(w, store.ErrConflict)
			return
		}
		if k.Tap != 0 {
			s.fail(w, 409, "keg_on_tap", "Take this keg off tap before removing it")
			return
		}
		if err := s.db.Delete(kegKind, id); err != nil {
			s.storeError(w, err)
			return
		}
		s.json(w, 200, map[string]bool{"deleted": true})
		return
	}
	var in KegInput
	if !s.decode(w, r, &in) {
		return
	}
	if message := in.validate(); message != "" {
		s.fail(w, 422, "invalid_keg", message)
		return
	}
	if in.Revision != k.Revision {
		s.storeError(w, store.ErrConflict)
		return
	}
	if k.Tap != 0 && in.State != "tapped" {
		s.fail(w, 409, "keg_on_tap", "Take this keg off tap before changing its status")
		return
	}
	if k.Tap == 0 && !slices.Contains([]string{"conditioning", "ready", "finished"}, in.State) {
		s.fail(w, 422, "invalid_keg", "Choose conditioning, ready or finished")
		return
	}
	now := time.Now().UTC()
	status := 200
	if id == "" {
		if in.ID == "" {
			in.ID = randomID()
		} else if !kegIDPattern.MatchString(in.ID) {
			s.fail(w, 422, "invalid_keg", "A keg ID is 32 lowercase hexadecimal characters")
			return
		}
		var saved keg
		if _, err := s.db.Get(kegKind, in.ID, &saved); err == nil {
			// The first reply was lost. Anything different is a separate edit.
			in.Revision = saved.Revision
			if saved.Revision == 1 && saved.BrewID == in.BrewID && reflect.DeepEqual(saved.kegDetails, in.kegDetails) {
				s.json(w, 200, saved)
				return
			}
			s.fail(w, 409, "keg_exists", "This keg was already added. Close this and edit it in the list")
			return
		} else if !errors.Is(err, store.ErrNotFound) {
			s.storeError(w, err)
			return
		}
		if in.BrewID != "" && !s.kegBrew(w, in.BrewID) {
			return
		}
		k.ID, k.BrewID, k.CreatedAt = in.ID, in.BrewID, now
		status = 201
	} else if in.BrewID != k.BrewID {
		s.fail(w, 422, "invalid_keg", "A keg stays with the brew it was filled from")
		return
	}
	if in.State != k.State {
		k.FinishedAt = nil
		switch in.State {
		case "finished":
			k.FinishedAt = &now
		case "conditioning":
			k.TappedAt = nil
		}
	}
	k.kegDetails = in.kegDetails
	if err := s.db.PutAll(k.write()); err != nil {
		s.storeError(w, err)
		return
	}
	s.json(w, status, k)
}

// kegBrew accepts a finished beer brew, not accessory recordings or cleaning.
func (s *Server) kegBrew(w http.ResponseWriter, id string) bool {
	var b domain.Brew
	if _, err := s.db.Get("brew", id, &b); err != nil {
		s.storeError(w, err)
		return false
	}
	if !brewCommand(b.Command) || b.Model == "picoferm" || b.Model == "picostill" {
		s.fail(w, 422, "invalid_brew", "Choose a brewing session")
		return false
	}
	if b.State == "recording" {
		s.fail(w, 409, "brew_in_progress", "Finish this brew before filling a serving keg")
		return false
	}
	return true
}

// guestTapBoard is public once the owner turns it on. It returns only what a
// guest reads beside the taps.
func (s *Server) guestTapBoard(w http.ResponseWriter, r *http.Request) {
	var list tapList
	var kegs []keg
	err := s.db.ReadSnapshot(r.Context(), func(snapshot *store.Snapshot) error {
		var err error
		list, kegs, err = loadTapList(snapshot)
		return err
	})
	if err != nil {
		s.storeError(w, err)
		return
	}
	if !list.GuestBoard {
		s.fail(w, 404, "guest_board_off", "The guest board is off")
		return
	}
	board := tapBoard{Name: list.Name, Demo: s.cfg.Demo, Design: list.Design, Taps: make([]tapBoardEntry, list.Taps)}
	for i := range board.Taps {
		board.Taps[i].Tap = i + 1
		if k := kegOnTap(kegs, i+1); k != nil {
			board.Taps[i].Beer, board.Taps[i].TappedAt = k.kegBeer.forGuests(list.Design), k.TappedAt
		}
	}
	s.json(w, 200, board)
}
