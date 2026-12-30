package stockfirmware

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/firmware"
	"github.com/jeffreydwalter/picobrew-pico-pro-firmware/server/internal/privatefs"
)

// These identities are shared with the factory 0.0.119 update verifier.
const (
	Z116Version = "0.0.116"
	Z119Version = "0.0.119"
	Z119Size    = 1634640
	Z119Digest  = "d84e0106b69aa8a51ed62e56ae7215eb90908569e0f666b829e03fbc34c30b27"
)

var ErrZApplicationDownload = errors.New("could not fetch the verified factory Z application")

// ZApplication is a public OEM application from firmware/upstream-manifest.json.
// Full flash captures containing calibration and device identity live separately.
type ZApplication struct {
	image
	version string
}

func (z ZApplication) Version() string  { return z.version }
func (z ZApplication) FileName() string { return z.name }
func (z ZApplication) Size() int64      { return z.size }
func (z ZApplication) Digest() string   { return z.sha256 }

func Z116Application() ZApplication {
	return ZApplication{version: Z116Version, image: image{
		name: "zseries_0_0_116.bin", size: 1596368,
		sha256: "27d9e792f6d7e589b41f29d1e3bd42828d3d1a9f315adc100b03fd53d8256097",
		blob: "2f2cc9874583f65e7743eb2be0eedef7b28717f0",
	}}
}

func ZApplications() [2]ZApplication {
	return [2]ZApplication{
		Z116Application(),
		{version: Z119Version, image: image{name: "zseries_0_0_119.bin", size: Z119Size, sha256: Z119Digest, blob: "0c6b60c8c6169ef33213b149ebbba11cf98abc72"}},
	}
}

func zApplicationDirectory(dataDir string) (string, error) {
	root, err := cacheDirectory(dataDir)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "z-series-applications")
	return dir, privateDirectory(dir)
}

func (z ZApplication) Read(dataDir string) ([]byte, error) {
	root := filepath.Join(dataDir, "stock-firmware")
	if err := privatefs.CheckDir(root); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "z-series-applications")
	if err := privatefs.CheckDir(dir); err != nil {
		return nil, err
	}
	f, err := privatefs.OpenSource(filepath.Join(dir, z.name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, z.size+1))
	if err != nil {
		return nil, err
	}
	if err := z.check(data); err != nil {
		return nil, err
	}
	return data, nil
}

func (z ZApplication) Save(ctx context.Context, dataDir string, source *firmware.GitHub) error {
	dir, err := zApplicationDirectory(dataDir)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, z.name)
	if _, err := z.read(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, ErrIntegrity) {
		return err
	}
	data, err := z.download(ctx, source)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrZApplicationDownload, err)
	}
	// Publish only fully verified bytes. A retry can replace a damaged copy.
	_, err = z.publish(dir, data, true)
	return err
}
