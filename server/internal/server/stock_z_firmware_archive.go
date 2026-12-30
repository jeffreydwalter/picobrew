package server

import (
	"errors"
	"net/http"
	"os"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/firmware"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/stockfirmware"
)

type stockZFirmwareImageView struct {
	Version  string `json:"version"`
	FileName string `json:"file_name"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
	Saved    bool   `json:"saved"`
}

type stockZFirmwareImageCatalog struct {
	Images []stockZFirmwareImageView `json:"images"`
}

func stockZImageView(z stockfirmware.ZApplication, saved bool) stockZFirmwareImageView {
	return stockZFirmwareImageView{Version: z.Version(), FileName: z.FileName(), Bytes: z.Size(), SHA256: z.Digest(), Saved: saved}
}

func (s *Server) stockZApplication(w http.ResponseWriter, r *http.Request) (stockfirmware.ZApplication, bool) {
	version := chi.URLParam(r, "version")
	for _, z := range stockfirmware.ZApplications() {
		if z.Version() == version {
			return z, true
		}
	}
	s.fail(w, 404, "stock_z_firmware_version", "This factory Z firmware version is unavailable.")
	return stockfirmware.ZApplication{}, false
}

func (s *Server) stockZFirmwareImageArchive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		var catalog stockZFirmwareImageCatalog
		for _, z := range stockfirmware.ZApplications() {
			_, err := z.Read(s.cfg.DataDir)
			if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, stockfirmware.ErrIntegrity) {
				s.internal(w, err)
				return
			}
			catalog.Images = append(catalog.Images, stockZImageView(z, err == nil))
		}
		s.json(w, 200, catalog)
		return
	}
	z, ok := s.stockZApplication(w, r)
	if !ok {
		return
	}
	err := z.Save(r.Context(), s.cfg.DataDir, &firmware.GitHub{HTTP: s.stockZImageClient})
	if errors.Is(err, stockfirmware.ErrZApplicationDownload) {
		s.fail(w, 502, "stock_z_firmware_source", "The Hub could not download and verify the factory image from GitHub. Try saving it again.")
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	s.json(w, 200, stockZImageView(z, true))
}

func (s *Server) stockZFirmwareImageDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	z, ok := s.stockZApplication(w, r)
	if !ok {
		return
	}
	data, err := z.Read(s.cfg.DataDir)
	if errors.Is(err, os.ErrNotExist) {
		s.fail(w, 404, "stock_z_image_missing", "Save this factory image to the Hub before downloading it.")
		return
	}
	if errors.Is(err, stockfirmware.ErrIntegrity) {
		s.fail(w, 409, "stock_z_image_integrity", "The saved factory image failed verification. Save it to the Hub again to replace it.")
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+z.FileName()+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if _, err := w.Write(data); err != nil {
		s.cfg.Logger.Debug("Factory image download ended", "error", err)
	}
}
