package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/domain"
)

type tapFixture struct {
	t    *testing.T
	s    *Server
	c    *http.Client
	url  string
	csrf string
}

func newTapFixture(t *testing.T) tapFixture {
	t.Helper()
	s, h, c := newTestServer(t)
	return tapFixture{t, s, c, h.URL + "/api/v1", signIn(t, c, h.URL)}
}
func (f tapFixture) call(method, path string, in any, want int, out any) string {
	f.t.Helper()
	status, body := request(f.t, f.c, method, f.url+path, f.csrf, in, nil)
	if status != want {
		f.t.Fatalf("%s %s: %d, want %d: %s", method, path, status, want, body)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			f.t.Fatal(err)
		}
	}
	return string(body)
}
func (f tapFixture) setup(taps int, guest bool) tapList {
	f.t.Helper()
	var list tapList
	f.call("PUT", "/taps", tapList{Name: "Garage", Taps: taps, GuestBoard: guest}, 200, &list)
	return list
}
func (f tapFixture) keg(name, state string) keg {
	f.t.Helper()
	var k keg
	f.call("POST", "/kegs", map[string]any{"name": name, "state": state, "notes": "private " + name, "liters": 9.5}, 201, &k)
	return k
}

func TestTapChangesKeepOneKegOnEachTap(t *testing.T) {
	f := newTapFixture(t)
	f.setup(2, false)
	first, second, young := f.keg("First", "ready"), f.keg("Second", "ready"), f.keg("Young", "conditioning")
	var view tapListView
	f.call("PUT", "/taps/1", TapChangeInput{KegID: first.ID, KegRevision: 1}, 200, &view)
	on := kegOnTap(view.Kegs, 1)
	if on == nil || on.ID != first.ID || on.State != "tapped" || on.TappedAt == nil || on.Revision != 2 {
		t.Fatalf("tapped keg: %+v", on)
	}
	for _, test := range []struct {
		name string
		path string
		in   TapChangeInput
		want int
	}{
		{"same keg on another tap", "/taps/2", TapChangeInput{KegID: first.ID, KegRevision: 2}, 409},
		{"conditioning keg", "/taps/2", TapChangeInput{KegID: young.ID, KegRevision: 1}, 409},
		{"unreviewed keg", "/taps/2", TapChangeInput{KegID: second.ID, KegRevision: 7}, 409},
		{"unknown keg", "/taps/2", TapChangeInput{KegID: "missing"}, 404},
		{"nothing to change", "/taps/2", TapChangeInput{}, 422},
		{"current keg not reviewed", "/taps/1", TapChangeInput{KegID: second.ID, KegRevision: 1}, 409},
		{"current keg revision missing", "/taps/1", TapChangeInput{CurrentKegID: first.ID, CurrentKeg: "finished"}, 409},
		{"current keg outcome missing", "/taps/1", TapChangeInput{KegID: second.ID, KegRevision: 1, CurrentKegID: first.ID, CurrentKegRevision: on.Revision}, 422},
		{"tap past the count", "/taps/3", TapChangeInput{KegID: second.ID, KegRevision: 1}, 404},
		{"tap zero", "/taps/0", TapChangeInput{KegID: second.ID, KegRevision: 1}, 404},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := f
			f.t = t
			f.call("PUT", test.path, test.in, test.want, nil)
			var after tapListView
			f.call("GET", "/taps", nil, 200, &after)
			if on := kegOnTap(after.Kegs, 1); on == nil || on.ID != first.ID || on.Revision != 2 || kegOnTap(after.Kegs, 2) != nil {
				t.Fatalf("rejected change altered the taps: %+v", after.Kegs)
			}
		})
	}
	f.call("PUT", "/taps/1", TapChangeInput{KegID: second.ID, KegRevision: 1, CurrentKegID: first.ID, CurrentKegRevision: on.Revision, CurrentKeg: "finished"}, 200, &view)
	if on = kegOnTap(view.Kegs, 1); on == nil || on.ID != second.ID {
		t.Fatalf("swap: %+v", view.Kegs)
	}
	var stored keg
	if _, err := f.s.db.Get(kegKind, first.ID, &stored); err != nil || stored.State != "finished" || stored.Tap != 0 || stored.FinishedAt == nil || stored.TappedAt == nil {
		t.Fatalf("finished keg: %+v %v", stored, err)
	}
	f.call("PUT", "/taps/1", TapChangeInput{CurrentKegID: second.ID, CurrentKegRevision: on.Revision, CurrentKeg: "ready"}, 200, nil)
	var empty tapListView
	f.call("GET", "/taps", nil, 200, &empty)
	if kegOnTap(empty.Kegs, 1) != nil {
		t.Fatal("tap still has a keg")
	}
	if _, err := f.s.db.Get(kegKind, second.ID, &stored); err != nil || stored.State != "ready" || stored.TappedAt == nil {
		t.Fatalf("returned keg: %+v %v", stored, err)
	}
}

func TestStaleChangeCannotFinishOrSwapRetappedKeg(t *testing.T) {
	f := newTapFixture(t)
	f.setup(1, false)
	outgoing, incoming := f.keg("Porter", "ready"), f.keg("Pale", "ready")
	f.call("PUT", "/taps/1", TapChangeInput{KegID: outgoing.ID, KegRevision: outgoing.Revision}, 200, nil)
	var reviewed tapListView
	f.call("GET", "/taps", nil, 200, &reviewed)
	on := kegOnTap(reviewed.Kegs, 1)
	if on == nil {
		t.Fatal("reviewed tap is empty")
	}
	finish := TapChangeInput{CurrentKegID: on.ID, CurrentKegRevision: on.Revision, CurrentKeg: "finished"}
	swap := finish
	swap.KegID, swap.KegRevision = incoming.ID, incoming.Revision

	// Another operator removes the same keg and puts it back.
	f.call("PUT", "/taps/1", TapChangeInput{CurrentKegID: on.ID, CurrentKegRevision: on.Revision, CurrentKeg: "ready"}, 200, nil)
	f.call("PUT", "/taps/1", TapChangeInput{KegID: on.ID, KegRevision: on.Revision + 1}, 200, nil)
	var retapped tapListView
	f.call("GET", "/taps", nil, 200, &retapped)
	for _, change := range []TapChangeInput{finish, swap} {
		f.call("PUT", "/taps/1", change, 409, nil)
		var after tapListView
		f.call("GET", "/taps", nil, 200, &after)
		if !reflect.DeepEqual(after.Kegs, retapped.Kegs) {
			t.Fatalf("stale request changed the kegs: before %+v, after %+v", retapped.Kegs, after.Kegs)
		}
	}
	current := kegOnTap(retapped.Kegs, 1)
	if current == nil || current.ID != on.ID || current.Revision <= on.Revision {
		t.Fatalf("re-tapped keg: %+v", current)
	}
	swap.CurrentKegRevision = current.Revision
	f.call("PUT", "/taps/1", swap, 200, nil)
}

func TestTapListSetupProtectsConnectedKegsAndEdits(t *testing.T) {
	f := newTapFixture(t)
	for _, taps := range []int{0, maxTaps + 1} {
		f.call("PUT", "/taps", tapList{Taps: taps}, 422, nil)
	}
	list := f.setup(2, false)
	for _, revision := range []int64{-1, 0, list.Revision + 1} {
		f.call("PUT", "/taps", tapList{Taps: 3, Revision: revision}, 409, nil)
	}
	f.call("PUT", "/taps", tapList{Taps: maxTaps, Revision: list.Revision}, 200, &list)
	list.Taps = 2
	f.call("PUT", "/taps", list, 200, &list)
	k := f.keg("Porter", "ready")
	f.call("PUT", "/taps/2", TapChangeInput{KegID: k.ID, KegRevision: 1}, 200, nil)
	list.Taps = 1
	f.call("PUT", "/taps", list, 409, nil)
	f.call("DELETE", "/kegs/"+k.ID+"?revision=2", nil, 409, nil)
	f.call("PUT", "/kegs/"+k.ID, map[string]any{"name": "Porter", "state": "finished", "revision": 2}, 409, nil)
	f.call("PUT", "/kegs/"+k.ID, map[string]any{"name": "Porter", "state": "tapped", "abv": 5.8, "revision": 1}, 409, nil)
	f.call("PUT", "/kegs/"+k.ID, map[string]any{"name": "Best Porter", "state": "tapped", "abv": 5.8, "revision": 2}, 200, &k)
	if k.Tap != 2 || k.TappedAt == nil || k.ABV == nil || *k.ABV != 5.8 {
		t.Fatalf("editing details moved the keg: %+v", k)
	}
	f.call("PUT", "/taps/2", TapChangeInput{CurrentKegID: k.ID, CurrentKegRevision: k.Revision, CurrentKeg: "finished"}, 200, nil)
	f.call("PUT", "/taps", list, 200, &list)
	f.call("DELETE", "/kegs/"+k.ID+"?revision=3", nil, 409, nil)
	f.call("DELETE", "/kegs/"+k.ID+"?revision=4", nil, 200, nil)
}

func TestKegValidation(t *testing.T) {
	f := newTapFixture(t)
	for name, change := range map[string]map[string]any{
		"blank name":           {"name": "  "},
		"long name":            {"name": strings.Repeat("a", 81)},
		"tapped without a tap": {"state": "tapped"},
		"unknown state":        {"state": "empty"},
		"long label":           {"label": strings.Repeat("a", 21)},
		"negative ABV":         {"abv": -0.1},
		"high IBU":             {"ibu": 201},
		"zero size":            {"liters": 0},
		"bad date":             {"filled_on": "2026-02-30"},
	} {
		t.Run(name, func(t *testing.T) {
			f := f
			f.t = t
			in := map[string]any{"name": "Ale", "state": "ready"}
			for key, value := range change {
				in[key] = value
			}
			f.call("POST", "/kegs", in, 422, nil)
		})
	}
	var k keg
	f.call("POST", "/kegs", map[string]any{"name": " Bière de Noël ", "state": "ready"}, 201, &k)
	if k.Name != "Bière de Noël" || k.ABV != nil || k.IBU != nil || k.Liters != nil {
		t.Fatalf("unknown values were filled in: %+v", k)
	}
}

func TestKegsFillOnlyFromFinishedBrews(t *testing.T) {
	f := newTapFixture(t)
	for _, b := range []domain.Brew{
		{ID: "done", Command: "brew", State: "completed", Model: "z-series"},
		{ID: "stock", Command: "brew", State: "ended", Model: "zymatic"},
		{ID: "live", Command: "brew", State: "recording", Model: "z-series"},
		{ID: "rinse", Command: "rinse", State: "completed", Model: "z-series"},
		{ID: "fermentation", Command: "brew", State: "completed", Model: "picoferm"},
	} {
		if _, err := f.s.db.Put("brew", b.ID, b, 0); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]int{"done": 201, "stock": 201, "live": 409, "rinse": 422, "fermentation": 422, "missing": 404} {
		f.call("POST", "/kegs", map[string]any{"name": "Ale", "state": "conditioning", "brew_id": id}, want, nil)
	}
	var k keg
	f.call("POST", "/kegs", map[string]any{"name": "Ale", "state": "ready", "brew_id": "done"}, 201, &k)
	f.call("PUT", "/kegs/"+k.ID, map[string]any{"name": "Ale", "state": "ready", "brew_id": "stock", "revision": 1}, 422, nil)
}

func TestGuestBoardIsPrivateUntilEnabled(t *testing.T) {
	f := newTapFixture(t)
	guest := func(method, path string, want int) string {
		t.Helper()
		status, body := request(t, http.DefaultClient, method, f.url+path, "", nil, nil)
		if status != want {
			t.Fatalf("guest %s %s: %d, want %d: %s", method, path, status, want, body)
		}
		return string(body)
	}
	guest("GET", "/tap-board", 404)
	list := f.setup(2, false)
	k := f.keg("Porter", "ready")
	f.keg("Secret Saison", "ready")
	f.call("PUT", "/taps/2", TapChangeInput{KegID: k.ID, KegRevision: 1}, 200, nil)
	guest("GET", "/tap-board", 404)
	list.GuestBoard = true
	f.call("PUT", "/taps", list, 200, &list)
	body := guest("GET", "/tap-board", 200)
	var board tapBoard
	if err := json.Unmarshal([]byte(body), &board); err != nil {
		t.Fatal(err)
	}
	if len(board.Taps) != 2 || board.Taps[0].Beer != nil || board.Taps[1].Beer == nil || board.Taps[1].Beer.Name != "Porter" || board.Demo {
		t.Fatalf("board: %s", body)
	}
	for _, private := range []string{"private", "Saison", "label", k.ID, "liters", "brew_id", "revision"} {
		if strings.Contains(body, private) {
			t.Errorf("guest board exposes %q: %s", private, body)
		}
	}
	guest("GET", "/taps", 401)
	guest("PUT", "/taps", 401)
	guest("PUT", "/taps/2", 401)
	guest("POST", "/kegs", 401)
	guest("PUT", "/kegs/"+k.ID, 401)
	guest("DELETE", "/kegs/"+k.ID+"?revision=2", 401)
	list.GuestBoard = false
	f.call("PUT", "/taps", list, 200, nil)
	guest("GET", "/tap-board", 404)
}

func TestTapListSurvivesRestartAndExport(t *testing.T) {
	dir := newTestDataDir(t)
	t.Run("save", func(t *testing.T) {
		s, h, c := newTestServerIn(t, dir)
		f := tapFixture{t, s, c, h.URL + "/api/v1", signIn(t, c, h.URL)}
		f.setup(1, false)
		k := f.keg("Porter", "ready")
		f.call("PUT", "/taps/1", TapChangeInput{KegID: k.ID, KegRevision: 1}, 200, nil)
	})
	s, h, c := newTestServerIn(t, dir)
	f := tapFixture{t, s, c, h.URL + "/api/v1", signIn(t, c, h.URL)}
	var view tapListView
	f.call("GET", "/taps", nil, 200, &view)
	if on := kegOnTap(view.Kegs, 1); on == nil || on.Name != "Porter" || view.Name != "Garage" {
		t.Fatalf("after restart: %+v", view)
	}
	archive := f.call("GET", "/backup", nil, 200, nil)
	z, err := zip.NewReader(bytes.NewReader([]byte(archive)), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tap-list.json", "keg.json"} {
		file, err := z.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		var rows []json.RawMessage
		err = json.NewDecoder(file).Decode(&rows)
		_ = file.Close()
		if err != nil || len(rows) != 1 {
			t.Fatalf("%s: %d rows %v", name, len(rows), err)
		}
	}
}

func TestDemoTapsStaySimulated(t *testing.T) {
	s, err := New(Config{DataDir: newTestDataDir(t), Demo: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	r := httptest.NewRequest("GET", "http://127.0.0.1/api/v1/tap-board", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var board tapBoard
	if err := json.Unmarshal(w.Body.Bytes(), &board); err != nil || w.Code != 200 {
		t.Fatalf("%d %s %v", w.Code, w.Body, err)
	}
	if !board.Demo || len(board.Taps) != 3 || board.Taps[1].Beer != nil {
		t.Fatalf("demo board: %+v", board)
	}
	kegs, err := listRecords[keg](s, kegKind)
	if err != nil || len(kegs) != 4 {
		t.Fatalf("%d kegs %v", len(kegs), err)
	}
}

func TestTwoHostsCannotFillOneTap(t *testing.T) {
	f := newTapFixture(t)
	f.setup(1, false)
	kegs := []keg{f.keg("First", "ready"), f.keg("Second", "ready")}
	// Holding the lock lines both changes up at the same open tap.
	f.s.tapMu.Lock()
	statuses := make(chan int, len(kegs))
	for _, k := range kegs {
		body, err := json.Marshal(TapChangeInput{KegID: k.ID, KegRevision: 1})
		if err != nil {
			t.Fatal(err)
		}
		r, err := http.NewRequest("PUT", f.url+"/taps/1", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", f.csrf)
		go func() {
			response, err := f.c.Do(r)
			if err != nil {
				statuses <- 0
				return
			}
			_ = response.Body.Close()
			statuses <- response.StatusCode
		}()
	}
	select {
	case status := <-statuses:
		f.s.tapMu.Unlock()
		t.Fatalf("a tap change did not wait its turn: %d", status)
	case <-time.After(100 * time.Millisecond):
	}
	f.s.tapMu.Unlock()
	if first, second := <-statuses, <-statuses; first+second != 200+409 {
		t.Fatalf("statuses: %d %d", first, second)
	}
	var view tapListView
	f.call("GET", "/taps", nil, 200, &view)
	tapped := 0
	for _, k := range view.Kegs {
		if k.Tap == 1 {
			tapped++
		}
	}
	if tapped != 1 {
		t.Fatalf("%d kegs on one tap", tapped)
	}
}

func TestKegKeepsTheDayItWasFirstTapped(t *testing.T) {
	f := newTapFixture(t)
	f.setup(1, false)
	k := f.keg("Porter", "ready")
	first := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f.call("PUT", "/taps/1", TapChangeInput{KegID: k.ID, KegRevision: 1}, 200, nil)
	if _, err := f.s.db.Get(kegKind, k.ID, &k); err != nil {
		t.Fatal(err)
	}
	k.TappedAt = &first
	if err := f.s.db.PutAll(k.write()); err != nil {
		t.Fatal(err)
	}
	f.call("PUT", "/taps/1", TapChangeInput{CurrentKegID: k.ID, CurrentKegRevision: k.Revision, CurrentKeg: "finished"}, 200, nil)
	f.call("PUT", "/kegs/"+k.ID, map[string]any{"name": "Porter", "state": "ready", "revision": 4}, 200, &k)
	if k.FinishedAt != nil {
		t.Fatalf("still finished: %+v", k)
	}
	var view tapListView
	f.call("PUT", "/taps/1", TapChangeInput{KegID: k.ID, KegRevision: 5}, 200, &view)
	if on := kegOnTap(view.Kegs, 1); on == nil || on.TappedAt == nil || !on.TappedAt.Equal(first) {
		t.Fatalf("tapped keg: %+v", on)
	}
}

func TestRepeatedKegRequestAddsOneKeg(t *testing.T) {
	f := newTapFixture(t)
	id := strings.Repeat("a1", 16)
	in := map[string]any{"id": id, "name": "Ale", "state": "ready", "abv": 5.1}
	f.call("POST", "/kegs", in, 201, nil)
	var k keg
	f.call("POST", "/kegs", in, 200, &k)
	if k.ID != id || k.Revision != 1 {
		t.Fatalf("repeated keg: %+v", k)
	}
	in["name"] = "Another Ale"
	f.call("POST", "/kegs", in, 409, nil)
	in["id"] = "../tap-list"
	f.call("POST", "/kegs", in, 422, nil)
	var view tapListView
	f.call("GET", "/taps", nil, 200, &view)
	if len(view.Kegs) != 1 || view.Kegs[0].Name != "Ale" {
		t.Fatalf("kegs: %+v", view.Kegs)
	}
}

func TestDemoRefusesARealTapList(t *testing.T) {
	dir := newTestDataDir(t)
	t.Run("save", func(t *testing.T) {
		s, h, c := newTestServerIn(t, dir)
		f := tapFixture{t, s, c, h.URL + "/api/v1", signIn(t, c, h.URL)}
		f.setup(1, true)
	})
	for range 2 {
		if s, err := New(Config{DataDir: dir, Demo: true}); err == nil {
			_ = s.Close()
			t.Fatal("demo mode opened a real tap list")
		}
	}
	s, _, _ := newTestServerIn(t, dir)
	kegs, err := listRecords[keg](s, kegKind)
	if err != nil || len(kegs) != 0 {
		t.Fatalf("simulated kegs were saved: %+v %v", kegs, err)
	}
	devices, err := s.db.List("device")
	if err != nil || len(devices) != 0 {
		t.Fatalf("simulated machines were saved: %d %v", len(devices), err)
	}
}
