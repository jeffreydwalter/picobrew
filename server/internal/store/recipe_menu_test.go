package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/store"
)

func TestAnotherHandleChangingAReviewedRecipeRejectsPublication(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "private", "hub.db")
	owner, editor := open(t, filename), open(t, filename)
	for _, id := range []string{"a", "b"} {
		if _, err := owner.Put("recipe", id, id, 0); err != nil {
			t.Fatal(err)
		}
	}
	const kind, brewer = "stock-z-sync", "240ac41d9ae4"
	if _, err := owner.Put(kind, brewer, "original menu", 0); err != nil {
		t.Fatal(err)
	}
	expected := map[string]int64{"a": 1, "b": 1}
	if _, err := editor.Put("recipe", "b", "changed", 1); err != nil {
		t.Fatal(err)
	}
	verifyUnchanged := func() {
		t.Helper()
		if _, err := owner.PutReviewedRecipeMenu(kind, brewer, "new menu", 1, expected); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("expected conflict: %v", err)
		}
		var value string
		if version, err := editor.Get(kind, brewer, &value); err != nil || version != 1 || value != "original menu" {
			t.Fatalf("partial update %s v%d %v", value, version, err)
		}
	}
	verifyUnchanged()
	if err := editor.Delete("recipe", "b"); err != nil {
		t.Fatal(err)
	}
	verifyUnchanged()
	delete(expected, "b")
	if _, err := owner.PutReviewedRecipeMenu(kind, brewer, "new menu", 1, expected); err != nil {
		t.Fatal(err)
	}
}
