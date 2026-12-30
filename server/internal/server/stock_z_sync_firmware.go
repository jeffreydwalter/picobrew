package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/firmware"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/stockfirmware"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/store"
)

const (
	stockZUpdateKind = "stock-z-sync-oem-update"
	stockZUpdateFrom = stockfirmware.Z116Version
	stockZUpdateTo   = stockfirmware.Z119Version

	// OEM application identity from firmware/upstream-manifest.json. The stock
	// Z downloads this URL itself and can hold at most 128 bytes of address.
	stockZUpdateAddress = "https://picobrewcontent.blob.core.windows.net/firmware/zseries/zseries_0_0_119.bin"
	stockZUpdateDigest  = stockfirmware.Z119Digest
	stockZUpdateSize    = stockfirmware.Z119Size
)

type stockZSyncFirmwareRequest struct {
	UID         string `json:"uid"`
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	ConfirmIdle bool   `json:"confirm_idle"`
}

type stockZSyncFirmwareView struct {
	State          string     `json:"state"`
	CurrentVersion string     `json:"current_version"`
	TargetVersion  string     `json:"target_version"`
	Eligible       bool       `json:"eligible"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	Reason         string     `json:"reason,omitempty"`
}

type stockZUpdateRecord struct {
	EnrollmentID string    `json:"enrollment_id"`
	BoilerType   int       `json:"boiler_type"`
	State        string    `json:"state"`
	ExpiresAt    time.Time `json:"expires_at"`
	Delivered    bool      `json:"delivered"`
}

func newStockZImageClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func verifyStockZUpdate(ctx context.Context, client *http.Client) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, stockZUpdateAddress, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	encoding := resp.Header.Get("Content-Encoding")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/octet-stream" ||
		resp.ContentLength != stockZUpdateSize || len(resp.TransferEncoding) != 0 || (encoding != "" && encoding != "identity") {
		return errors.New("unexpected response from the OEM firmware source")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(resp.Body, stockZUpdateSize+1))
	if err != nil {
		return err
	}
	if n != stockZUpdateSize || hex.EncodeToString(h.Sum(nil)) != stockZUpdateDigest {
		return errors.New("OEM image differs from the archived application")
	}
	return nil
}

func (record stockZUpdateRecord) pending() bool {
	return record.State == "offered" || record.State == "reported"
}

func (s *Server) stockZUpdateRecord(m stockZSyncMachine) (stockZUpdateRecord, int64, error) {
	var record stockZUpdateRecord
	v, err := s.db.Get(stockZUpdateKind, m.UID, &record)
	if errors.Is(err, store.ErrNotFound) {
		return stockZUpdateRecord{}, 0, nil
	}
	if record.EnrollmentID != m.EnrollmentID {
		record = stockZUpdateRecord{}
	}
	return record, v, err
}

func stockZUpdateView(m stockZSyncMachine, record stockZUpdateRecord, now time.Time, sessionActive bool) stockZSyncFirmwareView {
	v := stockZSyncFirmwareView{CurrentVersion: m.Firmware, TargetVersion: stockZUpdateTo, State: record.State}
	switch {
	case m.Firmware != stockZUpdateFrom:
		v.Reason = "Factory updates from the Hub require a Z reporting 0.0.116."
		if m.Firmware == stockZUpdateTo {
			v.Reason = "The module reports factory firmware 0.0.119."
		}
	case sessionActive:
		v.Reason = "The module has an open brew session. Wait for it to finish before updating."
	case m.BoilerType != 0 && m.BoilerType != 1:
		v.Reason = "The module must report a recognized boiler type."
	case m.LastSeen.After(now) || now.Sub(m.LastSeen) > stockZRecentAge:
		v.Reason = "Wait for a new check-in from this module before offering an update."
	default:
		v.Eligible = true
	}
	if record.pending() {
		if now.Before(record.ExpiresAt) {
			v.ExpiresAt = &record.ExpiresAt
		} else {
			v.State = "expired"
		}
	} else if record.State == "" {
		v.State = "unavailable"
		if v.Eligible {
			v.State = "available"
		}
	}
	return v
}

// Called only for an actual ZState report. Delivering an address cannot prove
// installation. Record confirmation only if this enrollment later reports 119.
func (s *Server) stockZUpdateOffer(uid, firmware string, boiler int) (string, error) {
	s.stockZSyncMu.Lock()
	defer s.stockZSyncMu.Unlock()
	m, err := s.stockZSyncForWire(uid)
	if errors.Is(err, store.ErrNotFound) { // Unenrolled sightings receive no update.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	record, version, err := s.stockZUpdateRecord(m)
	if err != nil || record.State == "" || m.Firmware != firmware || m.BoilerType != boiler {
		return "", err
	}
	var address string
	before := record
	switch {
	case record.State == "confirmed" && firmware != stockZUpdateTo:
		// A subsequent stock restore requires a new approval. An earlier
		// successful offer is no longer evidence about this installation.
		record = stockZUpdateRecord{EnrollmentID: m.EnrollmentID}
	case boiler != record.BoilerType:
		if record.pending() {
			record.State = "withdrawn"
		}
	case firmware == stockZUpdateTo && record.Delivered:
		record.State = "confirmed"
	case !record.pending():
		return "", nil
	case firmware != stockZUpdateFrom:
		record.State = "withdrawn"
	case !time.Now().Before(record.ExpiresAt):
		record.State = "expired"
	default:
		busy, err := s.stockZSessionActive(m)
		if err != nil || busy {
			return "", err
		}
		// A saved offer can outlive its archive, including after a restore
		// of an older Hub database. A brewer check-in can only read it.
		if _, err := stockfirmware.Z116Application().Read(s.cfg.DataDir); err != nil {
			s.cfg.Logger.Warn("Withdrawing factory Z update because its original application archive is unavailable", "error", err)
			record.State = "withdrawn"
			break
		}
		address = stockZUpdateAddress
		record.Delivered = true
		record.State = "reported"
	}
	if before != record {
		if _, err := s.db.Put(stockZUpdateKind, uid, record, version); err != nil {
			return "", err
		}
	}
	return address, nil
}

func (s *Server) stockZSyncFirmware(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Demo {
		s.fail(w, 403, "simulation", "Stock firmware operations require a live Hub")
		return
	}
	uid := stockZSyncUID(chi.URLParam(r, "machine"))
	if uid == "" {
		s.fail(w, 400, "uid", "Invalid Z module identifier")
		return
	}
	if r.Method == http.MethodPut {
		var in stockZSyncFirmwareRequest
		if !s.decode(w, r, &in) {
			return
		}
		if stockZSyncUID(in.UID) != uid || in.FromVersion != stockZUpdateFrom || in.ToVersion != stockZUpdateTo || !in.ConfirmIdle {
			s.fail(w, 422, "stock_z_firmware", "Confirm this idle module and the factory update from 0.0.116 to 0.0.119")
			return
		}
	}
	s.stockZSyncMu.Lock()
	defer s.stockZSyncMu.Unlock()
	m, err := s.stockZSyncForWire(uid)
	if err != nil {
		s.storeError(w, err)
		return
	}
	record, version, err := s.stockZUpdateRecord(m)
	if err != nil {
		s.storeError(w, err)
		return
	}
	busy, err := s.stockZSessionActive(m)
	if err != nil {
		s.storeError(w, err)
		return
	}
	now := time.Now().UTC()
	view := stockZUpdateView(m, record, now, busy)
	if r.Method == http.MethodGet {
		s.json(w, 200, view)
		return
	}
	if r.Method == http.MethodDelete {
		// Persist the revocation even when an approval might still be checking
		// its source. Its compare-and-swap must see this newer decision.
		if record.State != "confirmed" {
			record.EnrollmentID = m.EnrollmentID
			record.State = "withdrawn"
		}
	} else {
		if !view.Eligible {
			s.fail(w, 409, "stock_z_firmware", view.Reason)
			return
		}
		original := stockfirmware.Z116Application()
		if record.pending() && now.Before(record.ExpiresAt) {
			if _, err := original.Read(s.cfg.DataDir); err == nil {
				s.json(w, 200, view)
				return
			}
		}
		// Network verification can take seconds. Leave check-ins and
		// revocations available throughout and recheck enrollment afterwards.
		s.stockZSyncMu.Unlock()
		verifyErr := verifyStockZUpdate(r.Context(), s.stockZImageClient)
		var archiveErr error
		if verifyErr == nil {
			archiveErr = original.Save(r.Context(), s.cfg.DataDir, &firmware.GitHub{HTTP: s.stockZImageClient})
		}
		s.stockZSyncMu.Lock()
		if verifyErr != nil {
			s.fail(w, 502, "stock_z_firmware_source", "The Hub could not verify PicoBrew’s 0.0.119 firmware download. No update was offered.")
			return
		}
		if archiveErr != nil {
			s.cfg.Logger.Warn("Could not preserve factory Z application before update", "error", archiveErr)
			s.fail(w, 502, "stock_z_firmware_backup", "The Hub could not save and verify the outgoing 0.0.116 factory application. The update was withheld.")
			return
		}
		current, err := s.stockZSyncForWire(uid)
		if err != nil {
			s.storeError(w, err)
			return
		}
		busy, err = s.stockZSessionActive(current)
		if err != nil {
			s.storeError(w, err)
			return
		}
		now = time.Now().UTC()
		if current.EnrollmentID != m.EnrollmentID || current.BoilerType != m.BoilerType || !stockZUpdateView(current, record, now, busy).Eligible {
			s.fail(w, 409, "stock_z_changed", "The module changed while checking the firmware source. Review its latest check-in.")
			return
		}
		m = current
		record = stockZUpdateRecord{EnrollmentID: m.EnrollmentID, BoilerType: m.BoilerType, State: "offered", ExpiresAt: now.Add(30 * time.Minute)}
	}
	if _, err := s.db.Put(stockZUpdateKind, uid, record, version); err != nil {
		s.storeError(w, err)
		return
	}
	s.json(w, 200, stockZUpdateView(m, record, now, busy))
}
