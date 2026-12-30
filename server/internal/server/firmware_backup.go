package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/device"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/firmware"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/privatefs"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/store"
)

const backupPackageKind = "firmware-backup-package"
const deviceBackupKind = "firmware-backup"

var errNoFirmwareBackup = errors.New("no verified package matches the running firmware")

func (s *Server) firmwareBackupError(w http.ResponseWriter, err error) {
	var remote *device.Error
	switch {
	case errors.Is(err, errNoFirmwareBackup):
		s.fail(w, 409, "firmware_backup_unavailable", "The Hub could not match a package to the firmware running on this machine. Choose a firmware source that offers this build, or use USB setup to back it up.")
	case errors.As(err, &remote):
		s.deviceError(w, err)
	default:
		s.firmwareError(w, err)
	}
}

func (s *Server) backupFirmware(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UID string `json:"device_uid"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if in.UID == "" {
		s.fail(w, 400, "invalid_backup", "Select the machine to back up.")
		return
	}
	d, ok := s.lookupRuntime(w, r)
	if !ok {
		return
	}
	if s.cfg.Demo || !d.commandMu.TryLock() {
		s.fail(w, 409, "backup_unavailable", "Backing up firmware requires an available physical machine.")
		return
	}
	defer d.commandMu.Unlock()
	d.mu.RLock()
	eligible := !d.updatingFirmware && !d.identityMismatch && otaEligible(d.view)
	d.mu.RUnlock()
	if !eligible || !s.registeredDevice(d) {
		s.fail(w, 409, "backup_unavailable", "Connect the idle, paired machine or use USB setup to back it up.")
		return
	}
	status, err := s.verifiedStatus(r.Context(), d)
	if err != nil {
		s.deviceError(w, err)
		return
	}
	if status.DeviceUID != in.UID || !status.Ready || status.Busy || status.Stopped {
		s.fail(w, 409, "device_changed", "Confirm the selected machine is idle.")
		return
	}
	receipt, err := s.backupDeviceFirmware(r.Context(), d, in.UID, status.Model, status.DisplayVariant)
	if err != nil {
		s.firmwareBackupError(w, err)
		return
	}
	s.json(w, 200, receipt)
}

// The caller holds this machine's command lock. Read the live running image even
// when a prior backup exists. A version number can refer to multiple builds.
func (s *Server) backupDeviceFirmware(ctx context.Context, d *runtimeDevice, uid, model, display string) (firmware.BackupReceipt, error) {
	reader, ok := d.adapter.(device.FirmwareBackupReader)
	if !ok {
		return firmware.BackupReceipt{}, errNoFirmwareBackup
	}
	image, err := reader.RunningFirmware(ctx, uid, model, display)
	if err != nil {
		return firmware.BackupReceipt{}, err
	}
	if image.UID != uid || image.Model != model || image.DisplayVariant != display || image.Version == "" || image.Size <= 0 || !firmware.ValidID(image.SHA256) {
		return firmware.BackupReceipt{}, errNoFirmwareBackup
	}
	d.mu.RLock()
	id := d.view.ID
	d.mu.RUnlock()
	return s.backupRunningImage(ctx, id, image)
}

func readWirelessPayload(archive []byte, c firmware.Candidate) (firmware.UpdatePayload, error) {
	switch {
	case c.SupportsFermOTA():
		return firmware.ReadPicoFermUpdate(archive, c)
	case c.SupportsFactoryOTA():
		return firmware.ReadFactoryUpdate(archive, c)
	default:
		return firmware.ReadUpdatePayload(archive)
	}
}

func candidateMayMatch(c firmware.Candidate, img firmware.RunningImage) bool {
	if !c.MatchesWirelessTarget(img.Model, img.DisplayVariant) || c.FirmwareVersion != img.Version || c.OTAProtocol != img.Protocol {
		return false
	}
	// A PicoFerm catalog describes bank zero. The bank-one identity is inside the package.
	if c.SupportsFermOTA() && img.Bank != nil && *img.Bank == 1 {
		return true
	}
	return c.BinarySHA256 == img.SHA256 && c.BinaryBytes == img.Size
}

func backupMatches(archive []byte, c firmware.Candidate, img firmware.RunningImage) bool {
	if !candidateMayMatch(c, img) {
		return false
	}
	p, err := readWirelessPayload(archive, c)
	if err != nil || p.Candidate != c {
		return false
	}
	switch {
	case c.SupportsFermOTA():
		if img.Bank == nil || *img.Bank < 0 || *img.Bank > 1 || p.PicoFerm == nil || img.BootstrapSHA256 != p.PicoFerm.BootstrapSHA256 {
			return false
		}
		bank := p.PicoFerm.Banks[*img.Bank]
		return bank.SHA256 == img.SHA256 && bank.Size == img.Size
	case c.SupportsCC3200OTA():
		for i, hash := range img.WebSHA256 {
			if firmware.Digest(p.Files[i+1]) != hash {
				return false
			}
		}
	}
	return true
}

func (s *Server) readFirmwareBackup(id string) ([]byte, error) {
	if !firmware.ValidID(id) {
		return nil, store.ErrNotFound
	}
	dir := filepath.Join(s.cfg.DataDir, "firmware-backups")
	if err := privatefs.CheckDir(dir); err != nil {
		return nil, err
	}
	data, err := privatefs.ReadFile(filepath.Join(dir, id+".zip"), firmware.MaxReleaseBytes)
	if err != nil {
		return nil, err
	}
	if firmware.Digest(data) != id {
		return nil, cacheCorrupt()
	}
	return data, nil
}

func (s *Server) retainBackupPackage(archive []byte, p firmware.Package) error {
	dir := filepath.Join(s.cfg.DataDir, "firmware-backups")
	if err := privatefs.EnsureDir(dir); err != nil {
		return err
	}
	if err := privatefs.CheckDir(dir); err != nil {
		return err
	}
	if _, err := s.readFirmwareBackup(p.ID); err != nil {
		if !errors.Is(err, os.ErrNotExist) && !isFirmwareCacheCorrupt(err) {
			return err
		}
		if err := writeFirmwareArchive(dir, p.ID, archive); err != nil {
			return err
		}
	}
	if runtime.GOOS != "windows" {
		f, err := os.Open(dir)
		if err != nil {
			return err
		}
		if err = errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	if _, err := s.readFirmwareBackup(p.ID); err != nil {
		return err
	}
	_, err := s.db.Put(backupPackageKind, p.ID, p, -1)
	return err
}

func (s *Server) matchBackupPackage(ctx context.Context, img firmware.RunningImage) (firmware.Package, []byte, error) {
	// Try the independent backups first, then ordinary staged packages. These
	// reads verify the archive digest again and never acquire new network data.
	for _, kind := range []string{backupPackageKind, firmwareRecordKind} {
		rows, err := s.db.List(kind)
		if err != nil {
			return firmware.Package{}, nil, err
		}
		for _, row := range rows {
			var p firmware.Package
			if err = json.Unmarshal(row, &p); err != nil {
				return p, nil, err
			}
			if !candidateMayMatch(p.Candidate, img) {
				continue
			}
			var data []byte
			if kind == backupPackageKind {
				data, err = s.readFirmwareBackup(p.ID)
			} else {
				data, err = s.readFirmwareArchive(p.ID)
			}
			if err == nil && backupMatches(data, p.Candidate, img) {
				return p, data, nil
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) && !isFirmwareCacheCorrupt(err) {
				return p, nil, err
			}
		}
	}
	catalog, err := s.savedCatalog()
	if err != nil {
		return firmware.Package{}, nil, err
	}
	var sourceErr error
	if catalog.Checked.IsZero() {
		catalog, sourceErr = s.refreshCatalog(ctx)
	}
	return s.fetchFirmwareBackup(ctx, img, catalog, firmware.HistoricalBackupReleases(), sourceErr)
}

func (s *Server) fetchFirmwareBackup(ctx context.Context, img firmware.RunningImage, catalog firmware.ReleaseCatalog, history []firmware.HistoricalRelease, sourceErr error) (firmware.Package, []byte, error) {
	// A rolling version can change bytes without changing its label. Only
	// inspect historical release records after the owner requested a backup.
	// Keep history out of acquisition settings and the advertised catalog.
	attempted := make(map[string]bool)
	fetch := func(index firmware.ReleaseCatalog, r firmware.Release, source string) (firmware.Package, []byte) {
		if !candidateMayMatch(r.Candidate, img) {
			return firmware.Package{}, nil
		}
		key := index.Repository + "/" + index.Commit + "/" + r.ArchiveSHA256
		if attempted[key] || ctx.Err() != nil {
			return firmware.Package{}, nil
		}
		attempted[key] = true
		data, err := s.firmwareGitHub.DownloadRelease(ctx, index, r)
		if err != nil {
			sourceErr = err
			return firmware.Package{}, nil
		}
		if !backupMatches(data, r.Candidate, img) {
			return firmware.Package{}, nil
		}
		return firmware.Package{Candidate: r.Candidate, ID: r.ArchiveSHA256, PackageBytes: len(data), CreatedAt: time.Now().UTC(), Validation: "passed", Provenance: firmware.Provenance{Source: source, Repository: index.Repository, Commit: index.Commit}}, data
	}
	for _, r := range catalog.Releases {
		if p, data := fetch(catalog, r, "library"); data != nil {
			return p, data, nil
		}
	}
	for _, r := range history {
		if r.SupportsFermOTA() && img.Bank != nil && *img.Bank == 1 && (r.Bank1SHA256 != img.SHA256 || r.Bank1Bytes != img.Size) {
			continue
		}
		index := firmware.ReleaseCatalog{Settings: firmware.Settings{Repository: firmware.DefaultRepository}, Commit: r.CatalogCommit}
		if p, data := fetch(index, r.Release, firmware.HistoricalBackupSource); data != nil {
			return p, data, nil
		}
	}
	if ctx.Err() != nil {
		return firmware.Package{}, nil, ctx.Err()
	}
	if sourceErr != nil {
		return firmware.Package{}, nil, sourceErr
	}
	return firmware.Package{}, nil, errNoFirmwareBackup
}

// Retained backups remain selectable when the operator removes a staged ZIP.
func (s *Server) firmwareChoices() ([]firmware.Package, error) {
	s.firmwareMu.Lock()
	defer s.firmwareMu.Unlock()
	backups, err := s.listFirmwareRecords(backupPackageKind)
	if err != nil {
		return nil, err
	}
	staged, err := s.listFirmwarePackages()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(backups))
	for i := range backups {
		backups[i].BackedUp = true
		seen[backups[i].ID] = true
	}
	for _, p := range staged {
		if !seen[p.ID] {
			backups = append(backups, p)
		}
	}
	return backups, nil
}

func (s *Server) firmwareForInstall(id string) (firmware.Package, []byte, error) {
	s.firmwareMu.Lock()
	defer s.firmwareMu.Unlock()
	var p firmware.Package
	_, err := s.db.Get(backupPackageKind, id, &p)
	if err == nil {
		data, backupErr := s.readFirmwareBackup(id)
		if backupErr == nil {
			return p, data, nil
		}
		// A verified staged copy has the same archive identity. Keep the
		// backup's provenance for the withdrawal check in either case.
		data, stageErr := s.readFirmwareArchive(id)
		if stageErr == nil {
			return p, data, nil
		}
		return p, nil, backupErr
	}
	if !errors.Is(err, store.ErrNotFound) {
		return p, nil, err
	}
	if _, err = s.db.Get(firmwareRecordKind, id, &p); err != nil {
		return p, nil, err
	}
	data, err := s.readFirmwareArchive(id)
	return p, data, err
}

func (s *Server) backupRunningImage(ctx context.Context, deviceID string, img firmware.RunningImage) (firmware.BackupReceipt, error) {
	p, data, err := s.matchBackupPackage(ctx, img)
	if err != nil {
		return firmware.BackupReceipt{}, err
	}
	if err = s.retainBackupPackage(data, p); err != nil {
		return firmware.BackupReceipt{}, err
	}
	result := firmware.BackupReceipt{RunningImage: img, PackageID: p.ID, SavedAt: time.Now().UTC()}
	_, err = s.db.Put(deviceBackupKind, deviceID, result, -1)
	return result, err
}

func (s *Server) downloadFirmwareBackup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "packageID")
	if !firmware.ValidID(id) {
		s.storeError(w, store.ErrNotFound)
		return
	}
	var p firmware.Package
	if _, err := s.db.Get(backupPackageKind, id, &p); err != nil {
		s.storeError(w, err)
		return
	}
	data, err := s.readFirmwareBackup(id)
	if err != nil {
		s.firmwareError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="picobrew-backup-`+id[:12]+`.zip"`)
	http.ServeContent(w, r, id+".zip", p.CreatedAt, bytes.NewReader(data))
}
