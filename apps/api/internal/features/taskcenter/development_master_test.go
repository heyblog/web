package taskcenter

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDevelopmentMasterIsExclusiveAndPersistent(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".dev", "master")
	key, err := createMaster(path)
	require.NoError(t, err)
	require.Len(t, key, 32)
	next, err := createMaster(path)
	require.NoError(t, err)
	require.Equal(t, key, next)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	require.NoError(t, os.WriteFile(path, []byte("damaged"), 0600))
	_, err = createMaster(path)
	require.ErrorIs(t, err, ErrRestoreMaster)
	info, err = os.Stat(path)
	require.NoError(t, err)
	require.EqualValues(t, len("damaged"), info.Size())
}
