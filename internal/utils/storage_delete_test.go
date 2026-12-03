package utils

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUploadKeyFromURL(t *testing.T) {
	key, ok := UploadKeyFromURL(UploadURL("123-abc.pdf"))
	assert.True(t, ok)
	assert.Equal(t, "123-abc.pdf", key)
	for _, bad := range []string{"", "/uploads/", "https://docs.google.com/x", "/uploads/../etc/passwd", "/uploads/a/b.pdf", `/uploads/a\b.pdf`, "uploads/x.pdf"} {
		_, ok := UploadKeyFromURL(bad)
		assert.False(t, ok, bad)
	}
}

func TestLocalStorage_DeleteAndList(t *testing.T) {
	dir := t.TempDir()
	s := NewLocalStorage(dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1-a.pdf"), []byte("x"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "2-b.pdf"), []byte("yy"), 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o755))

	var keys []string
	require.NoError(t, s.List(context.Background(), func(o StoredObject) error {
		keys = append(keys, o.Key)
		return nil
	}))
	assert.ElementsMatch(t, []string{"1-a.pdf", "2-b.pdf"}, keys, "directories are skipped")

	require.NoError(t, s.Delete("1-a.pdf"))
	require.NoError(t, s.Delete("1-a.pdf"), "deleting a missing key is fine")
	_, err := os.Stat(filepath.Join(dir, "1-a.pdf"))
	assert.ErrorIs(t, err, os.ErrNotExist)

	assert.Error(t, s.Delete("../2-b.pdf"), "a key with a path is refused")
	assert.Error(t, s.Delete(""))

	require.NoError(t, NewLocalStorage(filepath.Join(dir, "missing")).List(context.Background(), func(StoredObject) error { return nil }),
		"a directory that doesn't exist yet lists as empty")
}

func TestMemoryStorage_Delete(t *testing.T) {
	s := NewMemoryStorage()
	s.Put("k.pdf", []byte("x"))
	require.NoError(t, s.Delete("k.pdf"))
	assert.False(t, s.Has("k.pdf"))
	require.NoError(t, s.Delete("k.pdf"))
}
