package wallpaper

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsManagedAICollectionPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), AICollectionsDirName)
	restore := SetAICollectionsRootDirForTest(root)
	defer restore()

	assert.Equal(t, filepath.Clean(root), AICollectionsRootDir())
	assert.True(t, IsManagedAICollectionPath(filepath.Join(root, "renoir_a1b2c3d4")))
	assert.False(t, IsManagedAICollectionPath(""))
	assert.False(t, IsManagedAICollectionPath("   "))
	assert.False(t, IsManagedAICollectionPath(root), "root directory itself must not be considered a managed child")
	assert.False(t, IsManagedAICollectionPath(filepath.Join(root, "..")), "parent traversal must be rejected")
	assert.False(t, IsManagedAICollectionPath(root+"_other"), "sibling prefix collision must be rejected")
	assert.False(t, IsManagedAICollectionPath(filepath.Join(root, "renoir", "nested")), "nested grandchild must be rejected")
	assert.False(t, IsManagedAICollectionPath(filepath.Join(t.TempDir(), "MyPhotos")), "user folder outside root must be rejected")
}

func TestAICollectionsRootDir_DefaultFallback(t *testing.T) {
	restore := SetAICollectionsRootDirForTest("")
	defer restore()

	got := AICollectionsRootDir()
	assert.Equal(t, AICollectionsDirName, filepath.Base(got))
}

func TestFormatCollectionTitleWithBadge(t *testing.T) {
	assert.Equal(t, "Renoir Paintings (AI Added)", FormatCollectionTitleWithBadge("Renoir Paintings", "renoir", "(AI Added)"))
	assert.Equal(t, "Renoir Paintings (AI Added)", FormatCollectionTitleWithBadge("  Renoir   Paintings (ai added) ", "renoir", "(AI Added)"))
	assert.Equal(t, "Dutch Golden Age (AI Added)", FormatCollectionTitleWithBadge("", "dutch golden age", "(AI Added)"))
	assert.Equal(t, "Art Collection (AI Added)", FormatCollectionTitleWithBadge("", "   ", "(AI Added)"))
	assert.Equal(t, "Renoir Paintings", FormatCollectionTitleWithBadge("Renoir Paintings", "renoir", ""))
}
