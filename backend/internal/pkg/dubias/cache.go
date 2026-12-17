package dubias

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Keep the manifest and compressed chunks in one file so a partial update
// never pairs a new bank with the previous detector.
func writeCache(path string, bank, compressed []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".references-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = binary.Write(f, binary.LittleEndian, uint32(len(bank)))
	if err == nil {
		_, err = f.Write(bank)
	}
	if err == nil {
		_, err = f.Write(compressed)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (u updater) restore(ctx context.Context) error {
	f, err := os.Open(u.cachePath)
	if err != nil {
		return err
	}
	defer f.Close()
	var size uint32
	if err := binary.Read(f, binary.LittleEndian, &size); err != nil {
		return err
	}
	if size == 0 || size > maxManifestSize {
		return errors.New("invalid cached manifest size")
	}
	bank := make([]byte, size)
	if _, err := io.ReadFull(f, bank); err != nil {
		return err
	}
	file, err := u.newerFile(bank)
	if err != nil || file == nil {
		return err
	}
	compressed, err := io.ReadAll(io.LimitReader(f, int64(file.Bytes)+1))
	if err != nil {
		return err
	}
	return u.install(ctx, file, bank, compressed, "cache")
}
