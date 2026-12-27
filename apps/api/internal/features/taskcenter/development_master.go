package taskcenter

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"

	"heyblog-api/internal/domain/proof"
)

var ErrRestoreMaster = errors.New("restore the original signing master key")
var errMasterFile = errors.New("cannot persist development signing master key, check directory permissions")

// ResolveSigningMaster runs after migrations, before handlers or maintenance can
// issue keys. Retired and revoked keys need only their public verification data.
func (r *Repository) ResolveSigningMaster(ctx context.Context, path string, explicit []byte) ([]byte, error) {
	key := explicit
	if path == "" && len(key) != 32 {
		return nil, ErrRestoreMaster
	}
	if len(key) == 0 {
		var err error
		key, err = readMaster(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, ErrRestoreMaster
		}
	}
	rows, err := r.db.Query(ctx, `SELECT id::text,encrypted_private_key FROM operations.signing_keys WHERE state IN ('generated','published','active')
 UNION ALL SELECT active_key_id::text,active_private_key FROM operations.edge_connections WHERE active_key_id IS NOT NULL
 UNION ALL SELECT pending_key_id::text,pending_private_key FROM operations.edge_connections WHERE pending_key_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var encrypted []byte
		if err := rows.Scan(&id, &encrypted); err != nil {
			return nil, err
		}
		if _, err := proof.Decrypt(key, id, encrypted); err != nil {
			return nil, ErrRestoreMaster
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(key) != 0 {
		return key, nil
	}
	return createMaster(path)
}

func readMaster(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 44 {
		return nil, ErrRestoreMaster
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, ErrRestoreMaster
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(filepath.Base(path))
	if err != nil {
		return nil, ErrRestoreMaster
	}
	key, err := base64.StdEncoding.Strict().DecodeString(string(raw))
	if err != nil || len(key) != 32 {
		return nil, ErrRestoreMaster
	}
	return key, nil
}

// Publish a complete 0600 file without replacing a concurrent first start.
func createMaster(path string) ([]byte, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, errMasterFile
	}
	f, err := os.CreateTemp(dir, ".signing-*")
	if err != nil {
		return nil, errMasterFile
	}
	defer func() { _ = os.Remove(f.Name()) }()
	key := make([]byte, 32)
	rand.Read(key)
	_, err = f.WriteString(base64.StdEncoding.EncodeToString(key))
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return nil, errMasterFile
	}
	if err = os.Link(f.Name(), path); errors.Is(err, os.ErrExist) {
		return readMaster(path)
	}
	if err != nil {
		return nil, errMasterFile
	}
	return key, nil
}
