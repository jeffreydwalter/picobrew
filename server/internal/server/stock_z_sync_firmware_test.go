package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/stockfirmware"
)

func stockZTestApplication(t *testing.T, fileName string) []byte {
	t.Helper()
	root := os.Getenv("PICO_FIRMWARE_LIBRARY")
	if root == "" {
		root = "../../../firmware"
	}
	bin, err := os.ReadFile(filepath.Join(root, "z-series", "oem", "upstream", fileName))
	if errors.Is(err, os.ErrNotExist) && os.Getenv("PICO_FIRMWARE_LIBRARY") == "" {
		t.Skip("archived OEM application is outside the standalone Hub")
	}
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func stockZTestSource(image []byte) *http.Response {
	resp := &http.Response{StatusCode: 200, Header: make(http.Header), ContentLength: stockZUpdateSize, Body: io.NopCloser(bytes.NewReader(image))}
	resp.Header.Set("Content-Type", "application/octet-stream")
	return resp
}

func TestStockZUpdateSourceRejectsIncompatibleTransfers(t *testing.T) {
	for _, testcase := range []struct {
		name string
		edit func(*http.Response)
	}{
		{"wrong image digest", func(r *http.Response) {}},
		{"overlong body", func(r *http.Response) { r.Body = io.NopCloser(bytes.NewReader(make([]byte, stockZUpdateSize+1))) }},
		{"short body", func(r *http.Response) { r.Body = http.NoBody }},
		{"wrong size", func(r *http.Response) { r.ContentLength++ }},
		{"unknown length", func(r *http.Response) { r.ContentLength = -1 }},
		{"chunked", func(r *http.Response) { r.TransferEncoding = []string{"chunked"} }},
		{"encoded", func(r *http.Response) { r.Header.Set("Content-Encoding", "gzip") }},
		{"wrong MIME", func(r *http.Response) { r.Header.Set("Content-Type", "text/plain") }},
		{"redirect", func(r *http.Response) { r.StatusCode = 302; r.Header.Set("Location", "https://invalid.example/") }},
	} {
		t.Run(testcase.name, func(t *testing.T) {
			client := newStockZImageClient()
			count := 0
			client.Transport = firmwareTransport(func(*http.Request) (*http.Response, error) {
				count++
				resp := stockZTestSource(make([]byte, stockZUpdateSize))
				testcase.edit(resp)
				return resp, nil
			})
			if verifyStockZUpdate(context.Background(), client) == nil || count != 1 {
				t.Fatalf("accepted the transfer or followed a redirect (%d requests)", count)
			}
		})
	}
	client := newStockZImageClient()
	client.Timeout = 30 * time.Millisecond
	client.Transport = firmwareTransport(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	if err := verifyStockZUpdate(context.Background(), client); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected a bounded timeout, got %v", err)
	}
}

func TestStockZFactoryUpdateApprovalAndReconciliation(t *testing.T) {
	bin := stockZTestApplication(t, "zseries_0_0_119.bin")
	original := stockfirmware.Z116Application()
	outgoing := stockZTestApplication(t, original.FileName())
	s, h, client := newTestServer(t)
	csrf := signIn(t, client, h.URL)
	const uid = "240ac4101160"
	const other = "240ac4101170"
	base := h.URL + "/api/v1/stock-z-sync"
	path := base + "/" + uid + "/firmware"
	approval := stockZSyncFirmwareRequest{UID: uid, FromVersion: stockZUpdateFrom, ToVersion: stockZUpdateTo, ConfirmIdle: true}
	checkIn := func(id, version string, boiler int, wantAddress string) {
		t.Helper()
		code, body := request(t, client, "PUT", h.URL+"/Vendors/input.cshtml?type=ZState&token="+id, "", map[string]any{"CurrentFirmware": version, "BoilerType": boiler}, nil)
		var reply struct {
			UpdateAddress    string
			IsUpdated        bool
			UpdateToFirmware *string
		}
		if code != 200 || json.Unmarshal(body, &reply) != nil || reply.UpdateAddress != wantAddress || reply.IsUpdated != (wantAddress == "-1") {
			t.Fatalf("check-in %s %s: %d %s", id, version, code, body)
		}
		if wantAddress != "-1" && (reply.UpdateToFirmware == nil || *reply.UpdateToFirmware != stockZUpdateTo) {
			t.Fatalf("missing target: %s", body)
		}
	}
	view := func(method string, data any, expectedCode int, state string) stockZSyncFirmwareView {
		t.Helper()
		code, body := request(t, client, method, path, csrf, data, nil)
		var result stockZSyncFirmwareView
		if code != expectedCode || (state != "" && (json.Unmarshal(body, &result) != nil || result.State != state)) {
			t.Fatalf("%s offer: %d %s (expected %d %s)", method, code, body, expectedCode, state)
		}
		return result
	}
	enroll := func(id string) {
		t.Helper()
		checkIn(id, stockZUpdateFrom, 0, "-1")
		if code, body := request(t, client, "POST", base, csrf, map[string]string{"name": "Test module", "uid": id}, nil); code != 201 {
			t.Fatalf("enroll: %d %s", code, body)
		}
	}
	enroll(uid)
	enroll(other)
	if !view("GET", nil, 200, "available").Eligible {
		t.Fatal("fresh .116 unit ineligible")
	}
	bad := approval
	bad.ConfirmIdle = false
	view("PUT", bad, 422, "")
	bad = approval
	bad.UID = other
	view("PUT", bad, 422, "")
	returnSource := func(target, previous []byte) {
		s.stockZImageClient.Transport = firmwareTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.github.com" && r.Method == "GET" {
				return stockZTestSource(previous), nil
			}
			if r.URL.String() != stockZUpdateAddress || r.Method != "GET" || r.Header.Get("Accept-Encoding") != "identity" {
				t.Errorf("unexpected source request: %v", r)
			}
			return stockZTestSource(target), nil
		})
	}
	returnSource(nil, nil)
	view("PUT", approval, 502, "")
	checkIn(uid, stockZUpdateFrom, 0, "-1")
	if _, err := os.Stat(filepath.Join(s.cfg.DataDir, "stock-firmware")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("update checks wrote to the archive: %v", err)
	}
	returnSource(bin, nil)
	view("PUT", approval, 502, "")
	checkIn(uid, stockZUpdateFrom, 0, "-1")
	returnSource(bin, outgoing)
	offered := view("PUT", approval, 200, "offered")
	saved, err := original.Read(s.cfg.DataDir)
	if err != nil || !bytes.Equal(saved, outgoing) {
		t.Fatalf("outgoing OEM application unavailable after approval: %v", err)
	}
	catalog := stockZArchiveList(t, client, h.URL)
	if !catalog[stockZUpdateFrom].Saved || catalog[stockZUpdateTo].Saved {
		t.Fatalf("upgrade backed up the wrong factory version: %+v", catalog)
	}
	retry := view("PUT", approval, 200, "offered")
	if offered.ExpiresAt == nil || retry.ExpiresAt == nil || !retry.ExpiresAt.Equal(*offered.ExpiresAt) {
		t.Fatal("retry extended offer")
	}
	// Between approval and delivery an operator may detach the backing disk
	// or restore a damaged file. Firmware check-ins must never refetch or
	// offer the target until the owner explicitly retries the upgrade.
	archivePath := filepath.Join(s.cfg.DataDir, "stock-firmware", "z-series-applications", original.FileName())
	if err := os.WriteFile(archivePath, []byte("damaged archive"), 0600); err != nil {
		t.Fatal(err)
	}
	s.stockZImageClient.Transport = firmwareTransport(func(*http.Request) (*http.Response, error) {
		t.Error("a check-in or status read attempted an automatic firmware download")
		return nil, errors.New("offline")
	})
	checkIn(uid, stockZUpdateFrom, 0, "-1")
	view("GET", nil, 200, "withdrawn")
	if _, err := original.Read(s.cfg.DataDir); !errors.Is(err, stockfirmware.ErrIntegrity) {
		t.Fatalf("damaged archive changed without an owner request: %v", err)
	}
	returnSource(bin, outgoing)
	view("PUT", approval, 200, "offered")
	if saved, err := original.Read(s.cfg.DataDir); err != nil || !bytes.Equal(saved, outgoing) {
		t.Fatalf("reapproval did not recover the outgoing image: %v", err)
	}
	checkIn(other, stockZUpdateFrom, 0, "-1")
	machine, err := s.stockZSyncForWire(uid)
	if err != nil {
		t.Fatal(err)
	}
	const report = `{"SessionType":0}`
	session, err := s.stockZSessionCreate(machine, -1, "RINSE", json.RawMessage(report))
	if err != nil {
		t.Fatal(err)
	}
	checkIn(uid, stockZUpdateFrom, 0, "-1")
	if busy := view("GET", nil, 200, "offered"); busy.Eligible || busy.Reason == "" {
		t.Fatal("active module was eligible for an update", busy)
	}
	view("PUT", approval, 409, "")
	if err = s.stockZSessionEnd(machine, session, -1, "RINSE", json.RawMessage(report)); err != nil {
		t.Fatal(err)
	}
	checkIn(uid, stockZUpdateFrom, 0, stockZUpdateAddress)
	view("GET", nil, 200, "reported")
	view("DELETE", nil, 200, "withdrawn")
	checkIn(uid, stockZUpdateFrom, 0, "-1")
	// A brewer may finish a download before its owner cancels future offers.
	checkIn(uid, stockZUpdateTo, 0, "-1")
	confirmed := view("GET", nil, 200, "confirmed")
	if confirmed.CurrentVersion != stockZUpdateTo || confirmed.Eligible {
		t.Fatal("already installed version offered")
	}
	view("PUT", approval, 409, "")
	checkIn(uid, stockZUpdateFrom, 0, "-1")
	if !view("GET", nil, 200, "available").Eligible {
		t.Fatal("restored .116 module should require fresh approval")
	}
}

func TestStockZFactoryOfferIdentityExpiryAndRevocation(t *testing.T) {
	s, _, _ := newTestServer(t)
	now := time.Now().UTC()
	m := stockZSyncMachine{stockZSyncSighting: stockZSyncSighting{UID: "240ac4101161", Firmware: stockZUpdateFrom, BoilerType: 0, LastSeen: now}, EnrollmentID: "new"}
	save := func(k string, v any) {
		t.Helper()
		if _, err := s.db.Put(k, m.UID, v, -1); err != nil {
			t.Fatal(err)
		}
	}
	save(stockZSyncKind, m)
	record := stockZUpdateRecord{EnrollmentID: "old", State: "offered", ExpiresAt: now.Add(time.Minute)}
	expect := func(fw string, boiler int, address string) {
		t.Helper()
		if got, err := s.stockZUpdateOffer(m.UID, fw, boiler); err != nil || got != address {
			t.Fatalf("unexpected offer %q %v", got, err)
		}
	}
	save(stockZUpdateKind, record)
	expect(m.Firmware, 0, "")
	record.EnrollmentID = m.EnrollmentID
	record.ExpiresAt = now.Add(-time.Second)
	save(stockZUpdateKind, record)
	expect(m.Firmware, 0, "")
	record.ExpiresAt = now.Add(time.Minute)
	record.BoilerType = 1
	save(stockZUpdateKind, record)
	expect(m.Firmware, 0, "")
	record.BoilerType = 0
	save(stockZUpdateKind, record)
	// An approval persisted by a previous Hub cannot authorize delivery unless
	// its outgoing application is recoverable. Check-in must not create it.
	expect(m.Firmware, 0, "")
	var withdrawn stockZUpdateRecord
	if _, err := s.db.Get(stockZUpdateKind, m.UID, &withdrawn); err != nil || withdrawn.State != "withdrawn" {
		t.Fatalf("missing archive did not withdraw a pending offer: %+v, %v", withdrawn, err)
	}
	if _, err := os.Stat(filepath.Join(s.cfg.DataDir, "stock-firmware")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("check-in created a missing archive: %v", err)
	}
	m.LastSeen = now.Add(-time.Hour)
	if stockZUpdateView(m, stockZUpdateRecord{}, now, false).Eligible {
		t.Fatal("stale module eligible")
	}
	m.LastSeen = now
	m.BoilerType = 2
	if stockZUpdateView(m, stockZUpdateRecord{}, now, false).Eligible {
		t.Fatal("unknown boiler eligible")
	}
}

func TestStockZWithdrawDuringSourceCheck(t *testing.T) {
	bin := stockZTestApplication(t, "zseries_0_0_119.bin")
	outgoing := stockZTestApplication(t, stockfirmware.Z116Application().FileName())
	s, h, client := newTestServer(t)
	csrf := signIn(t, client, h.URL)
	m := stockZSyncMachine{stockZSyncSighting: stockZSyncSighting{UID: "240ac4101161", Firmware: stockZUpdateFrom, BoilerType: 1, LastSeen: time.Now().UTC()}, EnrollmentID: "original"}
	if _, err := s.db.Put(stockZSyncKind, m.UID, m, 0); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	s.stockZImageClient.Transport = firmwareTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.github.com" {
			return stockZTestSource(outgoing), nil
		}
		close(entered)
		<-release
		return stockZTestSource(bin), nil
	})
	path := h.URL + "/api/v1/stock-z-sync/" + m.UID + "/firmware"
	done := make(chan int, 1)
	go func() {
		code, _ := request(t, client, "PUT", path, csrf, stockZSyncFirmwareRequest{m.UID, stockZUpdateFrom, stockZUpdateTo, true}, nil)
		done <- code
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("source not requested")
	}
	code, _ := request(t, client, "DELETE", path, csrf, nil, nil)
	close(release)
	if code != 200 || <-done != 409 {
		t.Fatalf("withdrawal during preflight lost: %d", code)
	}
	if address, err := s.stockZUpdateOffer(m.UID, m.Firmware, m.BoilerType); err != nil || address != "" {
		t.Fatal("withdrawn offer returned", address, err)
	}
}
