package server

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/recipe"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/store"
)

const (
	stockZSyncKind     = "stock-z-sync"
	stockZRecentKind   = "stock-z-sync-sightings"
	stockZObservedKind = "stock-z-sync-last-check-in"
	stockZRecentAge    = 15 * time.Minute
)

type stockZSyncSighting struct {
	UID        string    `json:"uid"`
	Firmware   string    `json:"firmware"`
	BoilerType int       `json:"boiler_type"`
	LastSeen   time.Time `json:"last_seen"`
}

type stockZSyncReview struct {
	RecipeID          string                               `json:"recipe_id"`
	Revision          int64                                `json:"revision"`
	ID                int32                                `json:"id"`
	Name              string                               `json:"name"`
	StepCount         int                                  `json:"step_count"`
	StartWaterML      int                                  `json:"start_water_ml"`
	BatchLiters       float64                              `json:"batch_liters,omitempty"`
	Ingredients       []domain.Ingredient                  `json:"ingredients,omitempty"`
	HopSlotsByMinute  map[int]int                          `json:"hop_slots_by_minute,omitempty"`
	Steps             []domain.MachineStep                 `json:"steps"`
	TemperatureLimits []recipe.StockZCloudTemperatureLimit `json:"temperature_limits,omitempty"`
	LabelChanges      []recipe.StockZLabelChange           `json:"label_changes,omitempty"`
}

type stockZSyncItem struct {
	stockZSyncReview
	// Preserve the exact validated bytes through SQLite JSON serialization.
	Program []byte `json:"program"`
}

type stockZSyncMachine struct {
	stockZSyncSighting
	Name         string           `json:"name"`
	EnrollmentID string           `json:"enrollment_id"`
	MenuRevision int64            `json:"menu_revision"`
	Items        []stockZSyncItem `json:"items"`
}

type stockZSyncSummary struct {
	stockZSyncSighting
	Name  string             `json:"name"`
	Items []stockZSyncReview `json:"items"`
}

func (m stockZSyncMachine) summary() stockZSyncSummary {
	result := stockZSyncSummary{stockZSyncSighting: m.stockZSyncSighting, Name: m.Name, Items: make([]stockZSyncReview, 0, len(m.Items))}
	for _, item := range m.Items {
		result.Items = append(result.Items, item.stockZSyncReview)
	}
	return result
}

func (s *Server) stockZSyncForWire(uid string) (stockZSyncMachine, error) {
	var m stockZSyncMachine
	_, err := s.db.Get(stockZSyncKind, uid, &m)
	if err == nil {
		_, err = s.loadStockZObservation(&m)
	}
	return m, err
}

// Keep frequent status writes small on Hub hosts with SD-card storage. Each
// observation belongs to one enrollment so it cannot follow a removed module.
func (s *Server) loadStockZObservation(m *stockZSyncMachine) (int64, error) {
	var seen stockZSyncSighting
	version, err := s.db.Get(stockZObservedKind, m.EnrollmentID, &seen)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	if err == nil {
		m.stockZSyncSighting = seen
	}
	return version, err
}

// Recent unclaimed sightings are a bounded collection. A factory check-in is
// an unauthenticated observation and cannot create a registration or menu.
func (s *Server) recentStockZ(now time.Time) ([]stockZSyncSighting, int64, error) {
	var recent []stockZSyncSighting
	version, err := s.db.Get(stockZRecentKind, "recent", &recent)
	if errors.Is(err, store.ErrNotFound) {
		return []stockZSyncSighting{}, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	return slices.DeleteFunc(recent, func(o stockZSyncSighting) bool { return now.Sub(o.LastSeen) > stockZRecentAge }), version, nil
}

func (s *Server) stockZSyncCheckIn(uid, firmware string, boiler int) (stockZSyncMachine, bool, error) {
	s.stockZSyncMu.Lock()
	defer s.stockZSyncMu.Unlock()
	now := time.Now().UTC()
	seen := stockZSyncSighting{UID: uid, Firmware: firmware, BoilerType: boiler, LastSeen: now}
	// Brewer polling is frequent. Persist a fresh timestamp at most once a
	// minute for a stable report, but persist firmware/boiler changes immediately.
	needsUpdate := func(o stockZSyncSighting) bool {
		return o.Firmware != firmware || o.BoilerType != boiler || now.Sub(o.LastSeen) >= time.Minute
	}
	var m stockZSyncMachine
	_, err := s.db.Get(stockZSyncKind, uid, &m)
	if err == nil {
		version, err := s.loadStockZObservation(&m)
		if err == nil && needsUpdate(m.stockZSyncSighting) {
			m.stockZSyncSighting = seen
			_, err = s.db.Put(stockZObservedKind, m.EnrollmentID, seen, version)
		}
		return m, true, err
	}
	if !errors.Is(err, store.ErrNotFound) {
		return m, false, err
	}
	recent, version, err := s.recentStockZ(now)
	if err != nil {
		return m, false, err
	}
	i := slices.IndexFunc(recent, func(o stockZSyncSighting) bool { return o.UID == uid })
	switch {
	case i >= 0:
		if !needsUpdate(recent[i]) {
			return m, false, nil
		}
		recent[i] = seen
	case len(recent) < 64:
		recent = append(recent, seen)
	default:
		return m, false, nil
	}
	_, err = s.db.Put(stockZRecentKind, "recent", recent, version)
	return m, false, err
}

func (s *Server) stockZSyncMachines(w http.ResponseWriter, r *http.Request) {
	s.stockZSyncMu.Lock()
	defer s.stockZSyncMu.Unlock()
	now := time.Now().UTC()
	recent, recentVersion, err := s.recentStockZ(now)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if r.Method == http.MethodGet {
		machines, err := listRecords[stockZSyncMachine](s, stockZSyncKind)
		if err != nil {
			s.storeError(w, err)
			return
		}
		rows := make([]stockZSyncSummary, 0, len(machines))
		known := make(map[string]bool, len(machines))
		for _, m := range machines {
			if _, err := s.loadStockZObservation(&m); err != nil {
				s.storeError(w, err)
				return
			}
			known[m.UID] = true
			rows = append(rows, m.summary())
		}
		recent = slices.DeleteFunc(recent, func(o stockZSyncSighting) bool { return known[o.UID] })
		sort.Slice(recent, func(i, j int) bool { return recent[i].LastSeen.After(recent[j].LastSeen) })
		w.Header().Set("Cache-Control", "no-store")
		s.json(w, 200, map[string]any{"machines": rows, "recent": recent})
		return
	}
	if s.cfg.Demo {
		s.fail(w, 403, "simulation", "Stock brewers connect to a live Hub")
		return
	}
	if r.Method == http.MethodDelete {
		uid := stockZSyncUID(chi.URLParam(r, "machine"))
		if uid == "" {
			s.fail(w, 400, "uid", "Invalid stock Z module UID")
			return
		}
		// Retire any pre-enrollment observation before removing the registration.
		if i := slices.IndexFunc(recent, func(o stockZSyncSighting) bool { return o.UID == uid }); i >= 0 {
			if _, err = s.db.Put(stockZRecentKind, "recent", slices.Delete(recent, i, i+1), recentVersion); err != nil {
				s.storeError(w, err)
				return
			}
		}
		m, err := s.stockZSyncForWire(uid)
		if errors.Is(err, store.ErrNotFound) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err != nil {
			s.storeError(w, err)
			return
		}
		if err = s.db.DeleteStockZRegistration(uid, m.EnrollmentID); err != nil {
			s.storeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var in struct {
		UID  string `json:"uid"`
		Name string `json:"name"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	uid, name := stockZSyncUID(in.UID), strings.TrimSpace(in.Name)
	if uid == "" || name == "" || len(name) > 80 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		s.fail(w, 422, "stock_z_sync", "Choose a stock Z module and enter a machine name of up to 80 characters.")
		return
	}
	// Enrollment binds an explicit owner choice to a recent factory check-in.
	// Existing enrollments retain their identity, menu and update authorization.
	if m, err := s.stockZSyncForWire(uid); err == nil {
		s.json(w, 200, m.summary())
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		s.storeError(w, err)
		return
	}
	for _, o := range recent {
		if o.UID == uid && (o.Firmware == "0.0.116" || o.Firmware == "0.0.119") {
			m := stockZSyncMachine{stockZSyncSighting: o, Name: name, EnrollmentID: randomID(), Items: []stockZSyncItem{}}
			if _, err = s.db.Put(stockZSyncKind, uid, m, 0); err != nil {
				s.storeError(w, err)
				return
			}
			s.json(w, 201, m.summary())
			return
		}
	}
	s.fail(w, 409, "stock_z_sighting", "Have this stock Z check in with the Hub, then select its UID.")
}

type stockZSyncRecipeSelection struct {
	RecipeID string `json:"recipe_id"`
	Revision int64  `json:"revision"`
}

// Keep newly issued menu IDs within nine decimal digits for stock clients.
// Already published entries retain their recorded ID and wire payload.
func stockZMenuID(enrollment string, ref stockZSyncRecipeSelection, profile string) int32 {
	hash := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d/%s", enrollment, ref.RecipeID, ref.Revision, profile)))
	return int32(1 + binary.BigEndian.Uint32(hash[:4])%999_999_999)
}

func (s *Server) stockZSyncRecipes(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Demo {
		s.fail(w, 403, "simulation", "Stock brewers connect to a live Hub")
		return
	}
	uid := stockZSyncUID(chi.URLParam(r, "machine"))
	if uid == "" {
		s.fail(w, 400, "uid", "Invalid stock Z module UID")
		return
	}
	s.stockZSyncMu.Lock()
	defer s.stockZSyncMu.Unlock()
	var m stockZSyncMachine
	version, err := s.db.Get(stockZSyncKind, uid, &m)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if r.Method == http.MethodDelete {
		id := chi.URLParam(r, "recipe_id")
		idx := slices.IndexFunc(m.Items, func(i stockZSyncItem) bool { return i.RecipeID == id })
		if idx < 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		m.Items = slices.Delete(m.Items, idx, idx+1)
		m.MenuRevision++
		if _, err = s.db.Put(stockZSyncKind, uid, m, version); err != nil {
			s.storeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var in struct {
		Recipes    []stockZSyncRecipeSelection `json:"recipes"`
		Publish    bool                        `json:"publish"`
		ReviewHash string                      `json:"review_hash,omitempty"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if len(in.Recipes) == 0 {
		s.fail(w, 422, "selection", "Select at least one saved recipe.")
		return
	}
	profile, ok := s.selectProfile("z")
	if !ok {
		s.fail(w, 500, "profile", "The Z equipment profile is unavailable.")
		return
	}
	pfp := profileFingerprint(profile)
	s.recipeMu.Lock()
	defer s.recipeMu.Unlock()
	versions := make(map[string]int64, len(in.Recipes))
	changes := make([]stockZSyncReview, 0, len(in.Recipes))
	for _, ref := range in.Recipes {
		if ref.RecipeID == "" || ref.Revision < 1 || versions[ref.RecipeID] != 0 {
			s.fail(w, 422, "selection", "Select each saved recipe and revision once.")
			return
		}
		var saved domain.Recipe
		if versions[ref.RecipeID], err = s.db.Get("recipe", ref.RecipeID, &saved); err != nil {
			s.storeError(w, err)
			return
		}
		if saved.Revision != ref.Revision {
			s.fail(w, 409, "recipe_revision", "The recipe changed. Review the current revision before publishing.")
			return
		}
		id := stockZMenuID(m.EnrollmentID, ref, pfp)
		compiled, err := recipe.CompileStockZCloud(saved, profile, id)
		if err != nil {
			s.fail(w, 422, "stock_z_recipe", saved.Name+": "+err.Error())
			return
		}
		item := stockZSyncItem{
			stockZSyncReview: stockZSyncReview{
				RecipeID: ref.RecipeID, Revision: ref.Revision, ID: id, Name: compiled.Name,
				StepCount: compiled.StepCount, StartWaterML: compiled.StartWaterML,
				BatchLiters: compiled.BatchLiters, Ingredients: compiled.Ingredients,
				HopSlotsByMinute: compiled.HopSlotsByMinute, Steps: compiled.Steps,
				TemperatureLimits: compiled.TemperatureLimits, LabelChanges: compiled.LabelChanges,
			},
			Program: compiled.Program,
		}
		idx := slices.IndexFunc(m.Items, func(i stockZSyncItem) bool { return i.RecipeID == ref.RecipeID })
		if idx >= 0 {
			m.Items[idx] = item
		} else {
			m.Items = append(m.Items, item)
		}
		changes = append(changes, item.stockZSyncReview)
	}
	names, ids := map[string]bool{}, map[int32]bool{}
	for _, i := range m.Items {
		name := strings.ToLower(i.Name)
		if names[name] || ids[i.ID] {
			s.fail(w, 422, "stock_z_menu", "Each recipe on this module needs a distinct display name and brewer ID.")
			return
		}
		names[name], ids[i.ID] = true, true
	}
	if !stockZSyncListFits(m.Items) {
		s.fail(w, 422, "stock_z_menu", "This menu exceeds the stock Z recipe list limits.")
		return
	}
	// Bind review to this registration and the full resulting menu, excluding
	// periodic sightings so a normal check-in never invalidates an open preview.
	data, err := json.Marshal(struct {
		Enrollment   string
		MenuRevision int64
		Items        []stockZSyncItem
	}{m.EnrollmentID, m.MenuRevision, m.Items})
	if err != nil {
		s.internal(w, err)
		return
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	if in.Publish {
		if hash != in.ReviewHash {
			s.fail(w, 409, "menu_changed", "Review the current recipe menu before publishing.")
			return
		}
		m.MenuRevision++
		if _, err = s.db.PutReviewedRecipeMenu(stockZSyncKind, uid, m, version, versions); err != nil {
			s.storeError(w, err)
			return
		}
	}
	s.json(w, 200, map[string]any{"items": changes, "published": in.Publish, "review_hash": hash})
}
