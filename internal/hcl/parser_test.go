package hcl

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsCandidateFileExtensions(t *testing.T) {
	assert.True(t, isCandidateFile("main.tf"))
	assert.True(t, isCandidateFile("main.tofu"))
	assert.True(t, isCandidateFile("main.hop"))

	assert.False(t, isCandidateFile("main.tf.json"))
	assert.False(t, isCandidateFile("readme.md"))
	assert.False(t, isCandidateFile("_hoptag_override.tf"))
	assert.False(t, isCandidateFile("_hoptag_override.tofu"))
	assert.False(t, isCandidateFile("_hoptag_override.hop"))
	assert.False(t, isCandidateFile("main.hoptag.tf"))
	assert.False(t, isCandidateFile("main.hoptag.hop"))
	assert.False(t, isCandidateFile("extra_override.tofu"))
}

func TestDiscoverFilesIncludesHopAndTofu(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"main.tf", "network.tofu", "stack.hop", "_hoptag_override.hop", "notes.md"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("\n"), 0644))
	}

	files, err := DiscoverFiles(dir, false)
	require.NoError(t, err)

	var names []string
	for _, path := range files {
		names = append(names, filepath.Base(path))
	}
	assert.Equal(t, []string{"main.tf", "network.tofu", "stack.hop"}, names)
}
