package interfaces

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nixys/nxs-backup/modules/backend/gpg"
)

type storageWithGPG struct {
	Storage
	encryptor *gpg.Encryptor
}

// EnableGPG associates a single encryptor with a configured list of destinations.
func (s Storages) EnableGPG(encryptor *gpg.Encryptor) {
	s[0] = storageWithGPG{Storage: s[0], encryptor: encryptor}
}

func unwrapStorage(st Storage) Storage {
	if configured, ok := st.(storageWithGPG); ok {
		return configured.Storage
	}
	return st
}

func encryptDumpObject(encryptor *gpg.Encryptor, object DumpObject) (DumpObject, error) {
	source, err := filepath.Abs(object.TmpFile)
	if err != nil {
		return object, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(source), ".nxs-gpg-")
	if err != nil {
		return object, fmt.Errorf("create encrypted backup workspace: %w", err)
	}
	destination := filepath.Join(dir, filepath.Base(source)+".gpg")
	if err := encryptor.Encrypt(source, destination); err != nil {
		return object, errors.Join(err, os.RemoveAll(dir))
	}
	if err := os.Remove(source); err != nil {
		return object, errors.Join(fmt.Errorf("remove unencrypted backup: %w", err), os.RemoveAll(dir))
	}
	object.TmpFile = destination
	object.encryptionDir = dir
	return object, nil
}
