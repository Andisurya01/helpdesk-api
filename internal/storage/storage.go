// Package storage menyimpan file lampiran. Sekarang disk lokal; antarmukanya sengaja kecil supaya
// nanti bisa diganti penyimpanan S3-compatible tanpa mengubah modul lain (lihat docs/TEKNOLOGI.md).
package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Storage interface {
	Put(ctx context.Context, key string, data []byte) error
	Open(ctx context.Context, key string) (io.ReadSeekCloser, error)
	Delete(ctx context.Context, key string) error
}

var ErrBadKey = errors.New("storage: kunci file tidak valid")

// Disk menyimpan file di bawah Dir. Kunci dibuat server (tanggal + UUID), bukan dari nama file pengguna.
type Disk struct{ Dir string }

func (d Disk) path(key string) (string, error) {
	if key == "" || strings.Contains(key, "..") || strings.ContainsAny(key, `\:`) || strings.HasPrefix(key, "/") {
		return "", ErrBadKey
	}
	return filepath.Join(d.Dir, filepath.FromSlash(key)), nil
}

func (d Disk) Put(_ context.Context, key string, data []byte) error {
	p, err := d.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	// Tulis ke file sementara lalu rename, supaya tidak pernah ada file setengah jadi.
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (d Disk) Open(_ context.Context, key string) (io.ReadSeekCloser, error) {
	p, err := d.path(key)
	if err != nil {
		return nil, err
	}
	return os.Open(p)
}

func (d Disk) Delete(_ context.Context, key string) error {
	p, err := d.path(key)
	if err != nil {
		return err
	}
	err = os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
