package uploads

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/igeargeek/sales-system-api/internal/utils"
)

func TestBackup_CopiesOnlyWhatsMissingAndMirrorRemoves(t *testing.T) {
	source, target := utils.NewMemoryStorage(), utils.NewMemoryStorage()
	source.Put("a.pdf", []byte("aaa"))
	source.Put("b.pdf", []byte("bbb"))
	source.Put("c.pdf", []byte("new size"))
	target.Put("b.pdf", []byte("bbb"))        // already backed up
	target.Put("c.pdf", []byte("old"))        // changed size: recopied
	target.Put("gone.pdf", []byte("deleted")) // no longer in storage

	rep, err := Backup(context.Background(), source, target, false)
	require.NoError(t, err)
	assert.Equal(t, 3, rep.SourceObjects)
	assert.Equal(t, 2, rep.Copied)
	assert.Equal(t, 1, rep.UpToDate)
	assert.Empty(t, rep.Failed)
	assert.True(t, target.Has("a.pdf"))
	assert.True(t, target.Has("gone.pdf"), "a plain backup never removes anything")

	rep, err = Backup(context.Background(), source, target, false)
	require.NoError(t, err)
	assert.Equal(t, 0, rep.Copied, "a second run has nothing to copy")
	assert.Equal(t, 3, rep.UpToDate)

	rep, err = Backup(context.Background(), source, target, true)
	require.NoError(t, err)
	assert.Equal(t, 1, rep.Removed)
	assert.False(t, target.Has("gone.pdf"), "mirror removes what storage no longer has")
	assert.Equal(t, 3, target.Len())
}
