package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/store"
)

func TestOneStaleRecordRejectsTheWholeChange(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "private", "hub.db"))
	for _, id := range []string{"outgoing", "incoming"} {
		if _, err := s.Put("keg", id, "before", 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Put("keg", "incoming", "edited", 1); err != nil {
		t.Fatal(err)
	}
	swap := func(incoming int64) error {
		return s.PutAll(store.RecordWrite{Kind: "keg", ID: "outgoing", Value: "after", Expected: 1}, store.RecordWrite{Kind: "keg", ID: "incoming", Value: "after", Expected: incoming})
	}
	if err := swap(1); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected conflict: %v", err)
	}
	var value string
	if version, err := s.Get("keg", "outgoing", &value); err != nil || version != 1 || value != "before" {
		t.Fatalf("partial update %s v%d %v", value, version, err)
	}
	if err := swap(2); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int64{"outgoing": 2, "incoming": 3} {
		if version, err := s.Get("keg", id, &value); err != nil || version != want || value != "after" {
			t.Fatalf("%s: %s v%d %v", id, value, version, err)
		}
	}
}
