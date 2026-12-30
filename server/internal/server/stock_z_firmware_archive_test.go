package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
)

const stockZArchiveEndpoint = "/api/v1/stock-z-firmware-images"

type archivedImageResult struct {
	Version  string `json:"version"`
	FileName string `json:"file_name"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
	Saved    bool   `json:"saved"`
}

func stockZArchiveList(t *testing.T, client *http.Client, hub string) map[string]archivedImageResult {
	t.Helper()
	code, body := request(t, client, http.MethodGet, hub+stockZArchiveEndpoint, "", nil, nil)
	var result struct {
		Images []archivedImageResult `json:"images"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &result) != nil || len(result.Images) != 2 {
		t.Fatalf("archive index: %d %s", code, body)
	}
	images := make(map[string]archivedImageResult)
	for _, image := range result.Images {
		images[image.Version] = image
	}
	for _, version := range []string{"0.0.116", "0.0.119"} {
		if _, ok := images[version]; !ok {
			t.Fatalf("missing %s in index %s", version, body)
		}
	}
	return images
}

func TestStockZFirmwareArchiveSaveRestartAndRepair(t *testing.T) {
	for _, version := range []string{"0.0.116", "0.0.119"} {
		t.Run(version, func(t *testing.T) {
			name := "zseries_" + strings.ReplaceAll(version, ".", "_") + ".bin"
			root := os.Getenv("PICO_FIRMWARE_LIBRARY")
			if root == "" {
				root = "../../../firmware"
			}
			image, err := os.ReadFile(filepath.Join(root, "z-series", "oem", "upstream", name))
			if errors.Is(err, os.ErrNotExist) && os.Getenv("PICO_FIRMWARE_LIBRARY") == "" {
				t.Skip("archived OEM application is outside the standalone Hub")
			}
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(image)
			want := archivedImageResult{Version: version, FileName: name, Bytes: int64(len(image)), SHA256: hex.EncodeToString(digest[:])}
			dir := newTestDataDir(t)
			path := filepath.Join(dir, "stock-firmware", "z-series-applications", name)
			blob := map[string]string{"0.0.116": "2f2cc9874583f65e7743eb2be0eedef7b28717f0", "0.0.119": "0c6b60c8c6169ef33213b149ebbba11cf98abc72"}[version]
			source := firmwareTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.URL.String() != "https://api.github.com/repos/jeffreydwalter/picobrew/git/blobs/"+blob || r.Header.Get("Accept") != "application/vnd.github.raw+json" {
					t.Errorf("unexpected archive source: %s %s", r.Method, r.URL.Redacted())
				}
				resp := stockZTestSource(image)
				resp.ContentLength = int64(len(image))
				return resp, nil
			})
			noNetwork := firmwareTransport(func(r *http.Request) (*http.Response, error) {
				t.Errorf("unexpected outbound request: %s", r.URL.Redacted())
				return nil, errors.New("offline")
			})
			endpoint := stockZArchiveEndpoint + "/" + version
			t.Run("save", func(t *testing.T) {
				s, h, c := newTestServerIn(t, dir)
				csrf := signIn(t, c, h.URL)
				s.stockZImageClient.Transport = noNetwork
				if got := stockZArchiveList(t, c, h.URL)[version]; got != want {
					t.Fatalf("initial image: %+v, want %+v", got, want)
				}
				if code, _ := request(t, c, http.MethodGet, h.URL+endpoint+"/download", "", nil, nil); code != http.StatusNotFound {
					t.Fatalf("missing download: %d", code)
				}
				if _, err := os.Lstat(filepath.Join(dir, "stock-firmware")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("browsing a fresh archive created disk state: %v", err)
				}
				s.stockZImageClient.Transport = source
				code, body := request(t, c, http.MethodPut, h.URL+endpoint, csrf, nil, nil)
				want.Saved = true
				var result archivedImageResult
				if code != http.StatusOK || json.Unmarshal(body, &result) != nil || result != want {
					t.Fatalf("save: %d %s, want %+v", code, body, want)
				}
				saved, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(saved, image) {
					t.Fatalf("stored application differs: %v", err)
				}
			})
			t.Run("restart offline and recover corruption", func(t *testing.T) {
				s, h, c := newTestServerIn(t, dir)
				s.stockZImageClient.Transport = noNetwork
				csrf := signIn(t, c, h.URL)
				if got := stockZArchiveList(t, c, h.URL)[version]; got != want {
					t.Fatalf("restarted index: %+v, want %+v", got, want)
				}
				if code, body := request(t, c, http.MethodPut, h.URL+endpoint, csrf, nil, nil); code != http.StatusOK {
					t.Fatalf("offline idempotent save: %d %s", code, body)
				}
				download := h.URL + endpoint + "/download"
				if runtime.GOOS != "windows" {
					if err := os.Chmod(path, 0400); err != nil {
						t.Fatal(err)
					}
					if !stockZArchiveList(t, c, h.URL)[version].Saved {
						t.Fatal("valid read-only archive was unavailable")
					}
				}
				resp, err := c.Get(download)
				if err != nil {
					t.Fatal(err)
				}
				export, readErr := io.ReadAll(resp.Body)
				resp.Body.Close()
				disposition, params, mimeErr := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
				if readErr != nil || resp.StatusCode != http.StatusOK || resp.ContentLength != want.Bytes || !bytes.Equal(export, image) ||
					resp.Header.Get("Content-Type") != "application/octet-stream" || mimeErr != nil || disposition != "attachment" || params["filename"] != name {
					t.Fatalf("offline download: status %d, %d bytes, headers %v, read %v", resp.StatusCode, len(export), resp.Header, readErr)
				}
				if runtime.GOOS != "windows" {
					fi, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					if fi.Mode().Perm() != 0400 {
						t.Fatalf("browsing changed the archive permissions to %v", fi.Mode().Perm())
					}
					if err := os.Chmod(path, 0600); err != nil {
						t.Fatal(err)
					}
				}
				corrupt := bytes.Clone(image)
				corrupt[len(corrupt)-1] ^= 0xff
				if err := os.WriteFile(path, corrupt, 0o600); err != nil {
					t.Fatal(err)
				}
				if got := stockZArchiveList(t, c, h.URL)[version]; got.Saved {
					t.Fatal("reported a corrupted copy as saved")
				}
				if code, body := request(t, c, http.MethodGet, download, "", nil, nil); code != http.StatusConflict || bytes.Equal(body, corrupt) {
					t.Fatalf("corrupt download: status %d, %d bytes", code, len(body))
				}
				s.stockZImageClient.Transport = source
				if code, body := request(t, c, http.MethodPut, h.URL+endpoint, csrf, nil, nil); code != http.StatusOK {
					t.Fatalf("repair: %d %s", code, body)
				}
				s.stockZImageClient.Transport = noNetwork
				if code, body := request(t, c, http.MethodGet, download, "", nil, nil); code != http.StatusOK || !bytes.Equal(image, body) {
					t.Fatalf("repaired download: status %d, %d bytes", code, len(body))
				}
			})
		})
	}
}

func TestStockZFirmwareArchiveRejectsInvalidSource(t *testing.T) {
	dir := newTestDataDir(t)
	s, h, c := newTestServerIn(t, dir)
	csrf := signIn(t, c, h.URL)
	const version = "0.0.116"
	initial := stockZArchiveList(t, c, h.URL)[version]
	endpoint := h.URL + stockZArchiveEndpoint + "/" + version
	s.stockZImageClient.Transport = firmwareTransport(func(*http.Request) (*http.Response, error) {
		t.Error("attempted to fetch an unknown version")
		return nil, errors.New("unexpected source request")
	})
	if code, _ := request(t, c, http.MethodPut, h.URL+stockZArchiveEndpoint+"/0.0.117", csrf, nil, nil); code != http.StatusNotFound {
		t.Fatalf("unsupported version: %d", code)
	}
	for _, tc := range []struct {
		name    string
		bytes   int64
		readErr error
	}{
		{"truncated transfer", initial.Bytes / 2, nil},
		{"interrupted stream", initial.Bytes / 2, io.ErrUnexpectedEOF},
		{"wrong digest", initial.Bytes, nil},
		{"overlong transfer", initial.Bytes + 65536, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := bytes.NewReader(make([]byte, tc.bytes))
			s.stockZImageClient.Transport = firmwareTransport(func(*http.Request) (*http.Response, error) {
				resp := stockZTestSource(nil)
				resp.ContentLength = initial.Bytes
				var body io.Reader = src
				if tc.readErr != nil {
					body = io.MultiReader(src, iotest.ErrReader(tc.readErr))
				}
				resp.Body = io.NopCloser(body)
				return resp, nil
			})
			if code, body := request(t, c, http.MethodPut, endpoint, csrf, nil, nil); code != http.StatusBadGateway {
				t.Fatalf("invalid source accepted: %d %s", code, body)
			}
			if read := tc.bytes - int64(src.Len()); read > initial.Bytes+1 {
				t.Fatalf("overlong transfer consumed %d bytes, limit %d", read, initial.Bytes+1)
			}
			if got := stockZArchiveList(t, c, h.URL)[version]; got.Saved {
				t.Fatalf("bad transfer marked saved: %+v", got)
			}
			entries, err := os.ReadDir(filepath.Join(dir, "stock-firmware", "z-series-applications"))
			if (err != nil && !errors.Is(err, os.ErrNotExist)) || len(entries) != 0 {
				t.Fatalf("bad transfer left archive files: %v, %v", entries, err)
			}
		})
	}
}
