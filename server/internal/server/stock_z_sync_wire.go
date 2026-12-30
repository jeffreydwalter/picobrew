package server

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The factory HTTP receiver accepts a fixed-length JSON response of at most
// 4096 bytes. The dial copies at most twenty references per list request.
const stockZWireJSONMax = 4096
const stockZSyncPageSize = 20

func stockZSyncUID(value string) string {
	if len(value) != 12 {
		return ""
	}
	if _, err := hex.DecodeString(value); err != nil {
		return ""
	}
	return strings.ToLower(value)
}

func stockZSyncDecode(w http.ResponseWriter, r *http.Request, value any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, stockZWireJSONMax))
	if err != nil || json.Unmarshal(body, value) != nil {
		http.Error(w, "invalid stock Z JSON request", http.StatusBadRequest)
		return false
	}
	return true
}

// All inputs to this encoder are plain JSON scalars, maps and menu records.
// The factory ArduinoJson parser does not decode active \u escapes.
func stockZSyncEncode(value any) []byte {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})
}

func stockZSyncReply(w http.ResponseWriter, data []byte) {
	if len(data) == 0 || len(data) > stockZWireJSONMax {
		http.Error(w, "response exceeds stock Z limits", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}

func (s *Server) stockZSyncWire(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Demo {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		http.Error(w, "stock brewer request required", http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "invalid stock Z query", http.StatusBadRequest)
		return
	}
	for _, values := range query {
		if len(values) != 1 {
			http.Error(w, "duplicate stock Z query field", http.StatusBadRequest)
			return
		}
	}
	uid := stockZSyncUID(query.Get("token"))
	if uid == "" || query.Has("type") == query.Has("ctl") {
		http.Error(w, "invalid stock Z request", http.StatusBadRequest)
		return
	}
	op := query.Get("type")
	if op == "ZState" && r.Method == http.MethodPut {
		s.stockZSyncState(w, r, uid)
		return
	}
	if op == "ZSession" || op == "ZSessionLog" {
		s.stockZSyncSessionWire(w, r, uid, op, query)
		return
	}
	list := query.Get("ctl") == "RecipeRefListController" && r.Method == http.MethodPost
	single := op == "RecipeRef" && r.Method == http.MethodPost
	detail := op == "Recipe" && r.Method == http.MethodGet
	if !list && !single && !detail {
		http.NotFound(w, r)
		return
	}
	machine, err := s.stockZSyncForWire(uid)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if list {
		s.stockZSyncList(w, r, machine.Items)
		return
	}
	var id int32
	if single {
		var ref struct {
			Kind *int
			ID   int32
		}
		if !stockZSyncDecode(w, r, &ref) {
			return
		}
		if ref.Kind == nil || *ref.Kind != 0 || ref.ID <= 0 {
			http.NotFound(w, r)
			return
		}
		id = ref.ID
	} else {
		value := query.Get("id")
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil || n <= 0 || value != strconv.FormatInt(n, 10) {
			http.Error(w, "invalid stock Z recipe ID", http.StatusBadRequest)
			return
		}
		id = int32(n)
	}
	for _, item := range machine.Items {
		if item.ID == id {
			if detail {
				stockZSyncReply(w, item.Program)
			} else {
				stockZSyncReply(w, stockZSyncEncode(stockZSyncMenuReference(item)))
			}
			return
		}
	}
	http.NotFound(w, r)
}

func (s *Server) stockZSyncState(w http.ResponseWriter, r *http.Request, uid string) {
	var report struct {
		CurrentFirmware string
		BoilerType      *int
	}
	if !stockZSyncDecode(w, r, &report) {
		return
	}
	if report.CurrentFirmware != stockZUpdateFrom && report.CurrentFirmware != stockZUpdateTo {
		http.Error(w, "unrecognized stock Z firmware", http.StatusUnprocessableEntity)
		return
	}
	if report.BoilerType == nil || *report.BoilerType < 0 || *report.BoilerType > 2 {
		http.Error(w, "invalid stock Z boiler type", http.StatusBadRequest)
		return
	}
	machine, enrolled, err := s.stockZSyncCheckIn(uid, report.CurrentFirmware, *report.BoilerType)
	if err != nil {
		s.storeError(w, err)
		return
	}
	address := "-1"
	registrationToken := uid
	var target *string
	if enrolled {
		registrationToken = "-1"
		offer, err := s.stockZUpdateOffer(uid, report.CurrentFirmware, *report.BoilerType)
		if err != nil {
			s.storeError(w, err)
			return
		}
		if offer != "" {
			version := stockZUpdateTo
			target = &version
			address = offer
		}
	}
	// The stock backend reserves 16 bytes for its alias. Hub machine names
	// remain intact; shorten only the label sent to the dial.
	alias := strings.NewReplacer("\u2028", " ", "\u2029", " ").Replace(machine.Name)
	for len(alias) > 16 {
		_, n := utf8.DecodeLastRuneInString(alias)
		alias = alias[:len(alias)-n]
	}
	// The Hub cannot infer the module's full cleaning history or its physical
	// resume point from uploaded samples. Preserve the OEM unknown sentinels.
	data := stockZSyncEncode(map[string]any{
		"IsRegistered": enrolled, "IsUpdated": target == nil, "TokenExpired": false,
		"UpdateAddress": address, "UpdateToFirmware": target, "CurrentFirmware": report.CurrentFirmware,
		"RegistrationToken": registrationToken, "ProgramUri": nil, "Alias": alias, "BoilerType": *report.BoilerType, "ZBackendError": 0,
		"SessionStats": map[string]int{"DirtySessionsSinceClean": -1, "LastSessionType": 16, "ResumableSessionID": -1},
	})
	stockZSyncReply(w, data)
}

type stockZSyncReference struct {
	ID   int32
	Kind int
	Name string
	Uri  *string
	Abv  int
	Ibu  int
}

func stockZSyncMenuReference(item stockZSyncItem) stockZSyncReference {
	return stockZSyncReference{ID: item.ID, Name: item.Name, Abv: -1, Ibu: -1}
}

type stockZSyncPage struct {
	Kind, MaxCount, Offset, TotalResults int
	Recipes                              []stockZSyncReference
}

func stockZSyncListPage(items []stockZSyncItem, kind, count, offset int) []byte {
	page := stockZSyncPage{Kind: kind, MaxCount: count, Offset: offset, Recipes: []stockZSyncReference{}}
	// Request kind 1 is "My recipes"; reference kind 0 fetches the saved
	// Zymatic-format recipe by its numeric ID. Other lists are for OEM kits.
	if kind == 1 {
		page.TotalResults = len(items)
		if offset < len(items) {
			end := offset + min(count, len(items)-offset)
			for _, item := range items[offset:end] {
				page.Recipes = append(page.Recipes, stockZSyncMenuReference(item))
			}
		}
	}
	return stockZSyncEncode(page)
}

func stockZSyncListFits(items []stockZSyncItem) bool {
	for offset := range items {
		if len(stockZSyncListPage(items, 1, stockZSyncPageSize, offset)) > stockZWireJSONMax {
			return false
		}
	}
	return true
}

func (s *Server) stockZSyncList(w http.ResponseWriter, r *http.Request, items []stockZSyncItem) {
	var request struct {
		Kind, MaxCount int
		Offset         *int32
	}
	if !stockZSyncDecode(w, r, &request) {
		return
	}
	if request.Kind < 1 || request.Kind > 4 || request.MaxCount < 1 || request.MaxCount > stockZSyncPageSize || request.Offset == nil || *request.Offset < 0 {
		http.Error(w, "invalid stock Z recipe page", http.StatusBadRequest)
		return
	}
	stockZSyncReply(w, stockZSyncListPage(items, request.Kind, request.MaxCount, int(*request.Offset)))
}
