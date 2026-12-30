package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func TestStockZSessionLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	open := func() *Store {
		t.Helper()
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := open()
	const uid = "30aea46e6a40"
	const other = "30aea46e6a42"
	const enrollment = "one"
	const name = "Mash & hops"
	machine := func(enrollment string) map[string]any {
		return map[string]any{"enrollment_id": enrollment,
			"items": []any{map[string]any{"id": 21, "name": name, "recipe_id": "library-beer", "revision": 3}}}
	}
	for id, reg := range map[string]string{uid: enrollment, other: "two"} {
		if _, err := first.Put("stock-z-sync", id, machine(reg), 0); err != nil {
			t.Fatal(err)
		}
	}
	create := json.RawMessage(`{"SessionType":6,"RecipeID":21,"Name":"Mash & hops","FirmwareVersion":"0.0.116"}`)
	log := json.RawMessage(`{"ThermoBlockTemp":47.25,"SecondsRemaining":240,"StepName":"Mash & rest"}`)
	end := json.RawMessage(`{"SessionType":6,"Name":"Mash & hops","DurationSec":120,"MaxTemp":184.5}`)
	if _, err := first.StartStockZSession(uid, enrollment, 21, "Another beer", create); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unpublished recipe: %v", err)
	}

	// A lost HTTP reply retried by more than one Hub process still gets
	// exactly one issued ID; each writer reads and claims inside SQLite.
	second := open()
	var ids [8]int32
	var errs [8]error
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			db := []*Store{first, second}[i%2]
			ids[i], errs[i] = db.StartStockZSession(uid, enrollment, 21, name, create)
		}(i)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil || id <= 0 || id != ids[0] {
			t.Fatalf("start %d: %d / %v (%v)", i, id, errs[i], ids)
		}
	}
	id := ids[0]
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	s := open()
	t.Cleanup(func() { s.Close() })
	if active, err := s.StockZSessionActive(uid, enrollment); err != nil || !active {
		t.Fatalf("active after restart: %t %v", active, err)
	}
	if err := s.ReportStockZSession(other, "two", id, 0, "", log, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign log: %v", err)
	}
	if _, err := s.StartStockZSession(uid, enrollment, -1, "RINSE", json.RawMessage(`{"SessionType":0}`)); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting start: %v", err)
	}
	// A published recipe might be edited or withdrawn during the brew.
	if _, err := s.Put("stock-z-sync", uid, map[string]any{"enrollment_id": enrollment, "items": []any{}}, 1); err != nil {
		t.Fatal(err)
	}
	if got, err := s.StartStockZSession(uid, enrollment, 21, name, create); err != nil || got != id {
		t.Fatalf("active retry after menu change: %d %v", got, err)
	}
	for n := 1; n <= 2; n++ {
		if err := s.ReportStockZSession(uid, enrollment, id, 0, "", log, false); err != nil {
			t.Fatal(err)
		}
		var saved StockZReport
		if _, err := s.Get(stockZLogKind, fmt.Sprintf("%d/%d", id, n), &saved); err != nil || saved.ReceivedAt.IsZero() || !matchZReport(saved.Body, log) {
			t.Fatalf("reading %d: %+v %v", n, saved, err)
		}
	}
	if err := s.ReportStockZSession(uid, enrollment, id, -1, "RINSE", end, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("wrong close: %v", err)
	}
	if err := s.ReportStockZSession(uid, enrollment, id, 21, name, end, true); err != nil {
		t.Fatal(err)
	}
	if active, err := s.StockZSessionActive(uid, enrollment); active || err != nil {
		t.Fatalf("active after close: %t %v", active, err)
	}
	if err := s.ReportStockZSession(uid, enrollment, id, 0, "", log, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("late reading: %v", err)
	}
	if _, err := s.StartStockZSession(uid, enrollment, 21, name, create); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unpublished new session: %v", err)
	}
	if _, err := s.StartStockZSession(uid, enrollment, -1, "OTHER", create); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown builtin: %v", err)
	}

	rinse := json.RawMessage(`{"RecipeID":-1,"Name":"RINSE","SessionType":0,"ZProgramId":1}`)
	rinseID, err := s.StartStockZSession(uid, enrollment, -1, "RINSE", rinse)
	if err != nil || rinseID <= id {
		t.Fatalf("rinse start: %d %v", rinseID, err)
	}
	if err := s.ReportStockZSession(uid, enrollment, id, 21, name, end, true); err != nil {
		t.Fatalf("prior close retry: %v", err)
	}
	if err := s.ReportStockZSession(uid, enrollment, id, 21, name, json.RawMessage(`{"DurationSec":0}`), true); !errors.Is(err, ErrConflict) {
		t.Fatalf("inconsistent close retry: %v", err)
	}
	if active, err := s.StockZSessionActive(uid, enrollment); err != nil || !active {
		t.Fatalf("new active session after prior close retry: %t %v", active, err)
	}
	var brew StockZSession
	if _, err := s.Get(stockZSessionKind, stockZSessionKey(id), &brew); err != nil || brew.LibraryID != "library-beer" || brew.Revision != 3 ||
		brew.End == nil || !matchZReport(brew.End.Body, end) || !matchZReport(brew.Create.Body, create) {
		t.Fatalf("brew report: %+v %v", brew, err)
	}
	if err := s.DeleteStockZRegistration(uid, enrollment); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put("stock-z-sync", uid, machine("new"), 0); err != nil {
		t.Fatal(err)
	}
	if active, err := s.StockZSessionActive(uid, "new"); active || err != nil {
		t.Fatalf("old session carried to new enrollment: %t %v", active, err)
	}
	if _, err := s.StartStockZSession(uid, enrollment, -1, "RINSE", rinse); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale start accepted: %v", err)
	}
	if err := s.ReportStockZSession(uid, enrollment, rinseID, -1, "RINSE", rinse, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale old enrollment accepted: %v", err)
	}
	if err := s.ReportStockZSession(uid, "new", rinseID, -1, "RINSE", rinse, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("new enrollment stole old session: %v", err)
	}
	if fresh, err := s.StartStockZSession(uid, "new", 21, name, create); err != nil || fresh <= rinseID {
		t.Fatalf("fresh enrollment start: %d %v", fresh, err)
	}
}
