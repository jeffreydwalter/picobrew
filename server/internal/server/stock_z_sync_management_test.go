package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/store"
)

func TestStockZMenuIDFitsNineDigits(t *testing.T) {
	// This input previously produced the ten-digit wire ID 1687170438.
	ref := stockZSyncRecipeSelection{RecipeID: "brown", Revision: 1}
	id := stockZMenuID("my-z", ref, "z-profile")
	if id < 1 || id > 999_999_999 {
		t.Fatalf("stock Z menu ID exceeds its decimal field: %d", id)
	}
}

func TestStockZSyncReviewedMenuSurvivesRestart(t *testing.T) {
	const uid = "240ac41d9ae4"
	const other = "240ac41d9ab0"
	const path = "/api/v1/stock-z-sync"
	dir := newTestDataDir(t)
	var frozen stockZSyncItem
	t.Run("register and publish", func(t *testing.T) {
		s, h, c := newTestServerIn(t, dir)
		api := picoMenuAPI{t: t, c: c, url: h.URL, token: signIn(t, c, h.URL)}
		reg := func(id string, want int) {
			t.Helper()
			api.call("POST", path, map[string]string{"uid": id, "name": "Garage Z"}, want)
		}
		reg(uid, 409)
		for _, id := range []string{uid, other} {
			api.call("PUT", "/Vendors/input.cshtml?type=ZState&token="+id, map[string]any{"CurrentFirmware": "0.0.116", "BoilerType": 1}, 200)
			reg(id, 201)
		}
		reg(uid, 200)
		r := domain.Recipe{Name: "Heat & rest", Kind: "native-program", SourceModel: "z",
			NativeProgram: &domain.MachineRecipe{ID: "original", Name: "Heat & rest", ZCloud: &domain.ZCloudProgram{StartWaterML: 9000, IsBeer: true}, Steps: []domain.MachineStep{{Name: "Mash", TargetF: 149, Minutes: 30, Location: 1}}}}
		saved := api.save(r)
		menuPath := path + "/" + uid + "/recipes"
		refs := []stockZSyncRecipeSelection{{RecipeID: saved.ID, Revision: saved.Revision}}
		input := map[string]any{"recipes": refs}
		var preview struct {
			Items []stockZSyncReview
			Hash  string `json:"review_hash"`
		}
		body := api.call("POST", menuPath, input, 200)
		if err := json.Unmarshal(body, &preview); err != nil || preview.Hash == "" || len(preview.Items) != 1 || preview.Items[0].StartWaterML != 9000 || preview.Items[0].ID <= 0 {
			t.Fatalf("preview %s, err %v", body, err)
		}
		if m, err := s.stockZSyncForWire(uid); err != nil || len(m.Items) != 0 {
			t.Fatalf("preview mutated menu: %+v %v", m, err)
		}
		input["publish"] = true
		input["review_hash"] = preview.Hash
		api.call("POST", path+"/"+other+"/recipes", input, 409)
		api.call("PUT", "/Vendors/input.cshtml?type=ZState&token="+uid, map[string]any{"CurrentFirmware": "0.0.119", "BoilerType": 1}, 200)
		api.call("POST", menuPath, input, 200)
		m, err := s.stockZSyncForWire(uid)
		if err != nil || len(m.Items) != 1 || !bytes.Contains(m.Items[0].Program, []byte("Heat & rest")) || m.Firmware != "0.0.119" {
			t.Fatalf("wire snapshot changed or escaped: %+v %v", m, err)
		}
		frozen = m.Items[0]
		saved.Name = "Changed & rested"
		saved.NativeProgram.Name = saved.Name
		api.save(saved)
		api.call("POST", menuPath, input, 409)
	})
	t.Run("reopen and remove", func(t *testing.T) {
		s, h, c := newTestServerIn(t, dir)
		api := picoMenuAPI{t: t, c: c, url: h.URL, token: signIn(t, c, h.URL)}
		wire := "/Vendors/input.cshtml?type=Recipe&token=" + uid + "&id=" + strconv.Itoa(int(frozen.ID))
		if got := api.call("GET", wire, nil, 200); !bytes.Equal(got, frozen.Program) {
			t.Fatalf("reopened detail changed: %s", got)
		}
		api.call("GET", "/Vendors/input.cshtml?type=Recipe&token="+other+"&id="+strconv.Itoa(int(frozen.ID)), nil, 404)
		menu := path + "/" + uid + "/recipes"
		in := map[string]any{"recipes": []stockZSyncRecipeSelection{{RecipeID: frozen.RecipeID, Revision: 2}}}
		var preview struct {
			Hash string `json:"review_hash"`
		}
		b := api.call("POST", menu, in, 200)
		if json.Unmarshal(b, &preview) != nil || preview.Hash == "" {
			t.Fatalf("bad preview %s", b)
		}
		api.call("DELETE", menu+"/"+frozen.RecipeID, nil, 204)
		in["publish"], in["review_hash"] = true, preview.Hash
		api.call("POST", menu, in, 409)
		api.call("GET", wire, nil, 404)
		api.call("DELETE", path+"/"+uid, nil, 204)
		api.call("POST", path, map[string]string{"uid": uid, "name": "New"}, 409)
		if _, err := s.stockZSyncForWire(uid); err != store.ErrNotFound {
			t.Fatalf("deleted registration: %v", err)
		}
	})
}

func TestStockZSyncRecentSightingsAreBoundedAndExpire(t *testing.T) {
	s, h, c := newTestServer(t)
	now := time.Now().UTC()
	recent := make([]stockZSyncSighting, 64)
	for i := range recent {
		recent[i] = stockZSyncSighting{UID: strconv.Itoa(i), Firmware: "0.0.116", LastSeen: now}
	}
	_, err := s.db.Put(stockZRecentKind, "recent", recent, 0)
	if err != nil {
		t.Fatal(err)
	}
	const uid = "240ac41d9ae4"
	if _, claimed, err := s.stockZSyncCheckIn(uid, "0.0.116", 1); err != nil || claimed {
		t.Fatalf("unexpected claim: %v, %v", claimed, err)
	}
	if seen, _, err := s.recentStockZ(now); err != nil || len(seen) != 64 {
		t.Fatalf("unbounded sightings: %d %v", len(seen), err)
	}
	recent[0].LastSeen = now.Add(-time.Hour)
	recent[0].UID = uid
	if _, err := s.db.Put(stockZRecentKind, "recent", recent, -1); err != nil {
		t.Fatal(err)
	}
	api := picoMenuAPI{t: t, c: c, url: h.URL, token: signIn(t, c, h.URL)}
	reg := map[string]string{"uid": uid, "name": "Garage"}
	api.call(http.MethodPost, "/api/v1/stock-z-sync", reg, 409)
	if _, _, err := s.stockZSyncCheckIn(uid, "0.0.116", 1); err != nil {
		t.Fatal(err)
	}
	api.call(http.MethodPost, "/api/v1/stock-z-sync", reg, 201)
}
