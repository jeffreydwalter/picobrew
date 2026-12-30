package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func seedStockZSyncWire(t *testing.T, s *Server, uid string, count int) stockZSyncMachine {
	t.Helper()
	machine := stockZSyncMachine{
		stockZSyncSighting: stockZSyncSighting{UID: uid, Firmware: "0.0.116", LastSeen: time.Now().UTC()},
		Name:               "Brewery module 你好", EnrollmentID: "bench-" + uid,
	}
	for i := 0; i < count; i++ {
		id := int32(10_000 + i)
		name := fmt.Sprintf("Brew %02d %s", i, "& "+strings.Repeat("x", 22))
		program := []byte(fmt.Sprintf(`{"ID":%d,"Name":%q,"TypeCode":"Beer","StartWater":11.3,"Steps":[{"Name":"Mash","Temp":152,"Time":60,"Location":1,"Drain":2}]}`, id, name))
		machine.Items = append(machine.Items, stockZSyncItem{
			stockZSyncReview: stockZSyncReview{ID: id, RecipeID: fmt.Sprintf("recipe-%d", i), Name: name, Revision: 1},
			Program:          program,
		})
	}
	if _, err := s.db.Put(stockZSyncKind, uid, machine, 0); err != nil {
		t.Fatal(err)
	}
	return machine
}

func TestStockZSyncWire(t *testing.T) {
	s, host, c := newTestServer(t)
	const uid = "30aea46e6a40"
	const other = "30aea46e6a42"
	base := host.URL + "/Vendors/input.cshtml?"
	stateURL := base + "type=ZState&token=" + strings.ToUpper(uid)
	for _, claimed := range []bool{false, true} {
		if claimed {
			seedStockZSyncWire(t, s, uid, 25)
		}
		status, data := request(t, c, "PUT", stateURL, "", map[string]any{"CurrentFirmware": "0.0.116", "BoilerType": 0}, nil)
		var state struct {
			IsRegistered, IsUpdated                 bool
			BoilerType                              int
			Alias, UpdateAddress, RegistrationToken string
			SessionStats                            struct{ DirtySessionsSinceClean, LastSessionType, ResumableSessionID int }
		}
		if status != 200 || json.Unmarshal(data, &state) != nil || state.IsRegistered != claimed || !state.IsUpdated || state.UpdateAddress != "-1" ||
			state.SessionStats.ResumableSessionID != -1 || state.SessionStats.DirtySessionsSinceClean != -1 || state.SessionStats.LastSessionType != 16 || state.BoilerType != 0 {
			t.Fatalf("incorrect default check-in: %d %s", status, data)
		}
		if claimed && (state.Alias == "" || !strings.HasPrefix("Brewery module 你好", state.Alias) || len(state.Alias) > 16) {
			t.Fatalf("invalid alias: %q", state.Alias)
		}
		if (!claimed && state.RegistrationToken != uid) || (claimed && state.RegistrationToken != "-1") {
			t.Fatalf("wrong dial registration token for claimed=%v: %q", claimed, state.RegistrationToken)
		}
	}
	menuURL := base + "ctl=RecipeRefListController&token=" + uid
	for _, page := range []struct{ kind, offset, count, wantTotal, wantCount int }{
		{1, 0, 20, 25, 20}, {1, 20, 20, 25, 5}, {1, 7, 2, 25, 2}, {1, 30, 1, 25, 0},
		{2, 0, 20, 0, 0}, {3, 0, 20, 0, 0}, {4, 0, 20, 0, 0},
	} {
		body := fmt.Sprintf(`{"Kind":%d,"Offset":%d,"MaxCount":%d}`, page.kind, page.offset, page.count)
		resp, err := c.Post(menuURL, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		var got stockZSyncPage
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json" ||
			len(resp.TransferEncoding) != 0 || resp.ContentLength != int64(len(data)) || len(data) > stockZWireJSONMax ||
			json.Unmarshal(data, &got) != nil || got.Kind != page.kind || got.TotalResults != page.wantTotal ||
			got.Offset != page.offset || got.MaxCount != page.count || got.Recipes == nil || len(got.Recipes) != page.wantCount {
			t.Fatalf("OEM menu envelope: %s => %s %s %q", body, resp.Status, resp.Header, data)
		}
		for j, item := range got.Recipes {
			if item.ID != int32(10000+j+page.offset) || item.Kind != 0 || item.Abv != -1 || item.Ibu != -1 || item.Uri != nil {
				t.Fatalf("wrong recipe reference %#v", item)
			}
		}
	}
	detailURL := base + "type=Recipe&id=10003&token="
	code, data := request(t, c, "GET", detailURL+uid, "", nil, nil)
	m, err := s.stockZSyncForWire(uid)
	if err != nil || code != 200 || !bytes.Equal(data, m.Items[3].Program) {
		t.Fatalf("lost recipe identity or snapshot: %d %s %v", code, data, err)
	}
	code, data = request(t, c, "POST", base+"type=RecipeRef&token="+uid, "", map[string]int{"Kind": 0, "ID": 10003}, nil)
	var ref stockZSyncReference
	if code != 200 || json.Unmarshal(data, &ref) != nil || ref.ID != 10003 || ref.Name != m.Items[3].Name {
		t.Fatalf("OEM individual reference: %d %s", code, data)
	}
	seedStockZSyncWire(t, s, other, 0)
	for _, bad := range []string{detailURL + other, detailURL + "100000000001", base + "type=Recipe&token=" + uid + "&id=1"} {
		if code, _ := request(t, c, "GET", bad, "", nil, nil); code != 404 {
			t.Fatalf("recipe escaped its publication: %s -> %d", bad, code)
		}
	}
}

func TestStockZSyncWireRejectsMalformedRequests(t *testing.T) {
	s, host, c := newTestServer(t)
	const uid = "30aea46e6a40"
	seedStockZSyncWire(t, s, uid, 1)
	base := host.URL + "/Vendors/input.cshtml?token=" + uid
	for _, test := range []struct {
		method, suffix, body string
		want                 int
	}{
		{"PUT", "&type=ZState", `{"CurrentFirmware":"0.0.115","BoilerType":0}`, 422},
		{"PUT", "&type=ZState", `{"CurrentFirmware":"0.0.116","BoilerType":-1}`, 400},
		{"PUT", "&type=ZState", `{"CurrentFirmware":"0.0.119"}`, 400},
		{"POST", "&ctl=RecipeRefListController", `{"Kind":1,"Offset":-1,"MaxCount":20}`, 400},
		{"POST", "&ctl=RecipeRefListController", `{"Kind":1,"Offset":0,"MaxCount":21}`, 400},
		{"POST", "&ctl=RecipeRefListController", `{"Kind":3,"Offset":0,"MaxCount":1,"SearchString":"` + strings.Repeat("x", stockZWireJSONMax) + `"}`, 400},
		{"GET", "&type=Recipe&id=2147483648", "", 400},
		{"GET", "&type=Recipe&id=3&id=4", "", 400},
		{"POST", "&ctl=RecipeRefListController&type=ZState", "{}", 400},
		{"POST", "&type=ZSession", "{}", 400},
		{"POST", "&type=ZSessionLog", "{}", 400},
		{"PUT", "&type=ZSession&id=-1", "{}", 400},
		{"POST", "&type=ZSession&id=1", "{}", 400},
		{"PUT", "&type=ZSessionLog", "{}", 404},
		{"GET", "&type=ResumableSession&id=1", "", 404},
	} {
		req, err := http.NewRequest(test.method, base+test.suffix, strings.NewReader(test.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != test.want {
			t.Errorf("%s %s = %d, want %d", test.method, test.suffix, res.StatusCode, test.want)
		}
	}
}

func TestStockZSyncDetectsListTooLargeForOEMBuffer(t *testing.T) {
	items := make([]stockZSyncItem, 21)
	for i := range items {
		items[i].ID = int32(i + 1)
		items[i].Name = strconv.Itoa(i) + strings.Repeat("a", 160)
	}
	if stockZSyncListFits(items) {
		t.Fatal("accepted an oversized dial response")
	}
	if !stockZSyncListFits(items[:1]) {
		t.Fatal("valid short list refused")
	}
}

func TestStockZSyncWireOnlineRecipeAndRinse(t *testing.T) {
	for _, firmware := range []string{stockZUpdateFrom, stockZUpdateTo} {
		t.Run(firmware, func(t *testing.T) {
			s, host, c := newTestServer(t)
			const uid = "30aea46e6a40"
			const other = "30aea46e6a42"
			m := seedStockZSyncWire(t, s, uid, 1)
			seedStockZSyncWire(t, s, other, 0)
			url := host.URL + "/Vendors/input.cshtml?token=" + uid
			check := func(method, path string, body any, want int) []byte {
				t.Helper()
				got, data := request(t, c, method, path, "", body, nil)
				if got != want {
					t.Fatalf("%s %s returned %d: %s, want %d", method, path, got, data, want)
				}
				return data
			}
			check("PUT", url+"&type=ZState", map[string]any{"CurrentFirmware": firmware, "BoilerType": 0}, 200)
			item := m.Items[0]
			report := map[string]any{"FirmwareVersion": firmware, "SessionType": 6, "RecipeID": item.ID, "ZProgramId": 24,
				"Name": item.Name, "DurationSec": 3600, "PressurePa": 100800, "MaxTemp": 66, "MaxTempAddedSec": 0,
				"GroupSession": false, "ProgramParams": map[string]any{"Abv": -1, "Ibu": -1, "Duration": 0, "Water": 0, "Intensity": 0, "Temperature": 0}}
			create := url + "&type=ZSession"
			check("POST", strings.Replace(create, uid, "000000000001", 1), report, 404)
			report["RecipeID"] = item.ID + 1
			check("POST", create, report, 404)
			report["RecipeID"] = item.ID
			report["ZProgramId"] = 13
			check("POST", create, report, 422)
			report["ZProgramId"] = 24
			var last int32
			for _, rinse := range []bool{false, true} {
				if rinse {
					report["SessionType"], report["ZProgramId"], report["RecipeID"], report["Name"] = 0, 1, -1, "RINSE"
				}
				reply := check("POST", create, report, 200)
				var opened struct{ ID int32 }
				if json.Unmarshal(reply, &opened) != nil || opened.ID <= last || len(reply) > 1024 {
					t.Fatalf("invalid OEM create acknowledgment: %s", reply)
				}
				last = opened.ID
				if retry := check("POST", create, report, 200); !bytes.Equal(reply, retry) {
					t.Fatalf("retry allocated another session: %s", retry)
				}
				log := url + "&type=ZSessionLog"
				sample := map[string]any{"ZSessionID": last, "ThermoBlockTemp": 45.5, "WortTemp": nil,
					"AmbientTemp": 19.0, "TargetTemp": 65.5, "StepName": nil, "SecondsRemaining": 2593, "ErrorCode": 0}
				check("POST", strings.Replace(log, uid, other, 1), sample, 404)
				if data := check("POST", log, sample, 200); string(data) != "{}" {
					t.Fatalf("wrong sample acknowledgment: %s", data)
				}
				end := create + "&id=" + strconv.Itoa(int(last))
				report["DurationSec"] = 3622
				check("PUT", end, report, 200)
				check("PUT", end, report, 200)
				check("POST", log, sample, 409)
			}
		})
	}
}
