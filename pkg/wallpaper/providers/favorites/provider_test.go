package favorites

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubPrefs struct {
	wallpaper.Preferences
}

func (stubPrefs) SetString(string, string) {}

func TestNewProvider(t *testing.T) {
	cfg := &wallpaper.Config{}
	p := NewProvider(cfg)
	assert.NotNil(t, p)
	assert.Equal(t, ProviderName, p.Name())
	assert.Equal(t, "Favorites", p.Title())
}

func TestParseURL(t *testing.T) {
	p := NewProvider(&wallpaper.Config{})

	url, err := p.ParseURL(wallpaper.FavoritesQueryID)
	assert.NoError(t, err)
	assert.Equal(t, wallpaper.FavoritesQueryID, url)

	_, err = p.ParseURL("http://google.com")
	assert.Error(t, err)
}

func TestAddAndRemoveFavorite(t *testing.T) {
	// Setup temporary directories
	tempDir := t.TempDir()
	rootDir := filepath.Join(tempDir, "favorites_root")
	sourceDir := filepath.Join(tempDir, "source")
	err := os.MkdirAll(sourceDir, 0755)
	require.NoError(t, err)

	// Create a dummy source image
	sourceImgPath := filepath.Join(sourceDir, "test_image.jpg")
	err = os.WriteFile(sourceImgPath, []byte("fake image content"), 0644)
	require.NoError(t, err)

	p := NewProvider(&wallpaper.Config{})
	p.SetTestConfig("localhost:0", rootDir) // Host irrelevant for this test

	img := provider.Image{
		ID:          "test_image",
		FilePath:    sourceImgPath,
		Attribution: "Test Author",
		ViewURL:     "http://example.com/view",
		Provider:    "Unsplash",
	}

	// 1. Test AddFavorite
	err = p.AddFavorite(img)
	assert.NoError(t, err)

	// Verify file exists in rootDir (Eventually, as it is async)
	destPath := filepath.Join(rootDir, "test_image.jpg")
	assert.Eventually(t, func() bool {
		_, err := os.Stat(destPath)
		return err == nil
	}, time.Second*2, time.Millisecond*50)

	// Verify content matches
	content, _ := os.ReadFile(destPath)
	assert.Equal(t, "fake image content", string(content))

	// Verify metadata
	metaPath := filepath.Join(rootDir, "metadata.json")
	assert.Eventually(t, func() bool {
		_, err := os.Stat(metaPath)
		return err == nil
	}, time.Second*2, time.Millisecond*50)

	// 2. Test IsFavorited
	assert.True(t, p.IsFavorited(img))

	nonFav := provider.Image{FilePath: filepath.Join(sourceDir, "other.jpg")}
	assert.False(t, p.IsFavorited(nonFav))

	// 3. Test RemoveFavorite
	err = p.RemoveFavorite(img)
	assert.NoError(t, err)

	assert.Eventually(t, func() bool {
		_, err := os.Stat(destPath)
		return os.IsNotExist(err)
	}, time.Second*2, time.Millisecond*50)

	assert.False(t, p.IsFavorited(img))
}

func TestHomeURL(t *testing.T) {
	tempDir := t.TempDir()
	p := NewProvider(&wallpaper.Config{})
	p.SetTestConfig("", tempDir)

	url := p.HomeURL()
	assert.NotEmpty(t, url)
	assert.Contains(t, url, "file://")

	// Basic format check
	// Should contain the tempDir path, but sanitized
	normalizedTemp := filepath.ToSlash(tempDir)
	assert.Contains(t, url, normalizedTemp)
}

func TestFetchImages(t *testing.T) {
	// Mock local API server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify expected URL path
		expectPath := fmt.Sprintf("/local/%s/%s/images", wallpaper.FavoritesNamespace, wallpaper.FavoritesCollection)
		if r.URL.Path != expectPath {
			http.NotFound(w, r)
			return
		}

		// Return mock JSON response
		resp := []map[string]string{
			{
				"id":          "img1",
				"url":         "/path/to/img1.jpg",
				"attribution": "Author 1",
				"product_url": "http://link1",
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer ts.Close()

	// Parse host from ts.URL (e.g., http://127.0.0.1:12345)
	host := ts.URL[7:] // Strip http://

	p := NewProvider(&wallpaper.Config{})
	tempDir := t.TempDir()
	p.SetTestConfig(host, tempDir)

	// Create a dummy file to bypass empty-folder optimization
	// The optimization checks for file existence but relies on API for actual data in this test
	dummy := filepath.Join(tempDir, "dummy.jpg")
	_ = os.WriteFile(dummy, []byte(""), 0644)

	images, err := p.FetchImages(context.Background(), "", 1)
	assert.NoError(t, err)
	require.Len(t, images, 1)
	assert.Equal(t, "img1", images[0].ID)
	assert.Equal(t, "/path/to/img1.jpg", images[0].Path)
	assert.Equal(t, "Author 1", images[0].Attribution)
	assert.Equal(t, ProviderName, images[0].Provider)
}

func TestFIFOEviction(t *testing.T) {
	tempDir := t.TempDir()
	rootDir := filepath.Join(tempDir, "favorites_root")
	sourceDir := filepath.Join(tempDir, "source")
	require.NoError(t, os.MkdirAll(sourceDir, 0755))

	p := NewProvider(&wallpaper.Config{})
	p.SetTestConfig("localhost:0", rootDir)
	p.SetTestMaxFavorites(3) // Low limit for fast testing
	defer p.Close()

	// Create and add 3 favorites with staggered times
	for i := 0; i < 3; i++ {
		name := fmt.Sprintf("img_%d", i)
		srcPath := filepath.Join(sourceDir, name+".jpg")
		require.NoError(t, os.WriteFile(srcPath, fmt.Appendf(nil, "content_%d", i), 0644))

		img := provider.Image{
			ID:       name,
			FilePath: srcPath,
		}
		require.NoError(t, p.AddFavorite(img))

		// Wait for async worker to process
		destPath := filepath.Join(rootDir, name+".jpg")
		assert.Eventually(t, func() bool {
			_, err := os.Stat(destPath)
			return err == nil
		}, 2*time.Second, 50*time.Millisecond, "File %s should exist", name)

		// Stagger modtimes so oldest is deterministic
		time.Sleep(50 * time.Millisecond)
	}

	// Verify all 3 exist
	assert.True(t, p.IsFavorited(provider.Image{ID: "img_0"}))
	assert.True(t, p.IsFavorited(provider.Image{ID: "img_1"}))
	assert.True(t, p.IsFavorited(provider.Image{ID: "img_2"}))

	// Add a 4th — should trigger FIFO eviction of img_0 (oldest)
	srcPath4 := filepath.Join(sourceDir, "img_3.jpg")
	require.NoError(t, os.WriteFile(srcPath4, []byte("content_3"), 0644))

	img4 := provider.Image{ID: "img_3", FilePath: srcPath4}
	require.NoError(t, p.AddFavorite(img4))

	// Wait for the 4th to be written
	assert.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(rootDir, "img_3.jpg"))
		return err == nil
	}, 2*time.Second, 50*time.Millisecond)

	// img_0 should have been evicted
	assert.Eventually(t, func() bool {
		return !p.IsFavorited(provider.Image{ID: "img_0"})
	}, 2*time.Second, 50*time.Millisecond, "img_0 should be evicted from favMap")

	assert.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(rootDir, "img_0.jpg"))
		return os.IsNotExist(err)
	}, 2*time.Second, 50*time.Millisecond, "img_0.jpg should be deleted from disk")

	// Others should still exist
	assert.True(t, p.IsFavorited(provider.Image{ID: "img_1"}))
	assert.True(t, p.IsFavorited(provider.Image{ID: "img_2"}))
	assert.True(t, p.IsFavorited(provider.Image{ID: "img_3"}))
}

func TestOrphanCleanup(t *testing.T) {
	tempDir := t.TempDir()
	rootDir := filepath.Join(tempDir, "favorites_root")
	require.NoError(t, os.MkdirAll(rootDir, 0755))

	// Create metadata.json with entries for files that don't exist on disk
	meta := map[string]interface{}{
		"files": map[string]interface{}{
			"real_image.jpg": map[string]string{
				"attribution": "Author A",
				"product_url": "http://example.com/a",
			},
			"orphan_image.jpg": map[string]string{
				"attribution": "Author B",
				"product_url": "http://example.com/b",
			},
			"another_orphan.png": map[string]string{
				"attribution": "Author C",
				"product_url": "http://example.com/c",
			},
		},
	}
	metaData, err := json.MarshalIndent(meta, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(rootDir, "metadata.json"), metaData, 0644))

	// Only create the "real" file on disk
	require.NoError(t, os.WriteFile(filepath.Join(rootDir, "real_image.jpg"), []byte("real"), 0644))

	// Create provider — loadInitialMetadata will run cleanOrphanMetadata
	p := NewProvider(&wallpaper.Config{})
	p.SetTestConfig("localhost:0", rootDir)
	defer p.Close()

	// real_image should be in favMap
	assert.True(t, p.IsFavorited(provider.Image{ID: "real_image"}))

	// orphans should be cleaned from favMap
	assert.False(t, p.IsFavorited(provider.Image{ID: "orphan_image"}))
	assert.False(t, p.IsFavorited(provider.Image{ID: "another_orphan"}))

	// Verify metadata.json was also cleaned
	updatedMeta, err := os.ReadFile(filepath.Join(rootDir, "metadata.json"))
	require.NoError(t, err)

	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal(updatedMeta, &parsed))

	filesMeta := parsed["files"].(map[string]interface{})
	assert.Contains(t, filesMeta, "real_image.jpg", "real_image.jpg should remain in metadata")
	assert.NotContains(t, filesMeta, "orphan_image.jpg", "orphan_image.jpg should be removed from metadata")
	assert.NotContains(t, filesMeta, "another_orphan.png", "another_orphan.png should be removed from metadata")
}

func TestClearFavorites(t *testing.T) {
	tempDir := t.TempDir()
	rootDir := filepath.Join(tempDir, "favorites_root")
	sourceDir := filepath.Join(tempDir, "source")
	require.NoError(t, os.MkdirAll(sourceDir, 0755))

	p := NewProvider(&wallpaper.Config{})
	p.SetTestConfig("localhost:0", rootDir)
	defer p.Close()

	// Add a couple of favorites
	for i := 0; i < 3; i++ {
		name := fmt.Sprintf("clear_img_%d", i)
		srcPath := filepath.Join(sourceDir, name+".jpg")
		require.NoError(t, os.WriteFile(srcPath, []byte("data"), 0644))
		require.NoError(t, p.AddFavorite(provider.Image{ID: name, FilePath: srcPath, Attribution: "Author"}))
	}

	// Wait for all 3 files AND their final metadata.json update to finish in the background worker
	assert.Eventually(t, func() bool {
		entries, _ := os.ReadDir(rootDir)
		imageCount := 0
		for _, e := range entries {
			if !e.IsDir() && filepath.Ext(e.Name()) != ".json" {
				imageCount++
			}
		}
		if imageCount < 3 {
			return false
		}
		metaBytes, err := os.ReadFile(filepath.Join(rootDir, "metadata.json"))
		if err != nil {
			return false
		}
		var meta struct {
			Files map[string]any `json:"files"`
		}
		if err := json.Unmarshal(metaBytes, &meta); err != nil {
			return false
		}
		return len(meta.Files) >= 3
	}, 3*time.Second, 50*time.Millisecond, "All 3 files and metadata entries should be written")

	// Now clear everything (extracted logic from CreateSettingsPanel)
	os.RemoveAll(rootDir)
	require.NoError(t, os.MkdirAll(rootDir, 0755))

	p.mu.Lock()
	p.favMap = make(map[string]bool)
	p.mu.Unlock()

	// Verify everything is wiped
	assert.False(t, p.IsFavorited(provider.Image{ID: "clear_img_0"}))
	assert.False(t, p.IsFavorited(provider.Image{ID: "clear_img_1"}))
	assert.False(t, p.IsFavorited(provider.Image{ID: "clear_img_2"}))

	entries, err := os.ReadDir(rootDir)
	require.NoError(t, err)
	assert.Empty(t, entries, "Favorites directory should be empty after clear")
}

func TestWorkerShutdown(t *testing.T) {
	p := NewProvider(&wallpaper.Config{})
	p.SetTestConfig("localhost:0", t.TempDir())

	// Close should not panic and should be idempotent
	p.Close()
	p.Close() // Second call should be safe
}

func TestAddFavorite_PrefersRawMasterOverFittedDerivative(t *testing.T) {
	tempDir := t.TempDir()
	favRoot := filepath.Join(tempDir, "favorite_images")
	downloadsDir := filepath.Join(tempDir, "wallpaper_downloads")
	fittedDir := filepath.Join(downloadsDir, "fitted", "quality", "facecrop", "3440x1440")
	require.NoError(t, os.MkdirAll(fittedDir, 0755))

	// Raw master is an uncropped portrait (.jpeg); derivative is a baked 3440x1440 framed .jpg
	masterPath := filepath.Join(downloadsDir, "MetMuseum_50799.jpeg")
	derivPath := filepath.Join(fittedDir, "MetMuseum_50799.jpg")
	require.NoError(t, os.WriteFile(masterPath, []byte("RAW-UNCROPPED-MASTER-BYTES"), 0644))
	require.NoError(t, os.WriteFile(derivPath, []byte("BAKED-3440x1440-FRAMED-DERIVATIVE"), 0644))

	p := NewProvider(&wallpaper.Config{})
	p.SetTestConfig("localhost:0", favRoot)
	defer p.Close()

	img := provider.Image{
		ID:          "MetMuseum_50799",
		Provider:    "MetMuseum",
		FilePath:    derivPath, // MonitorController sets FilePath to the active fitted derivative
		Attribution: "Tara, the Buddhist Savior",
		ViewURL:     "https://www.metmuseum.org/art/collection/search/50799",
	}

	require.NoError(t, p.AddFavorite(img))

	expectedDest := filepath.Join(favRoot, "MetMuseum_50799.jpeg")
	require.Eventually(t, func() bool {
		_, err := os.Stat(expectedDest)
		return err == nil
	}, 2*time.Second, 25*time.Millisecond, "Raw master with true extension (.jpeg) must be copied into favorite_images")

	gotBytes, err := os.ReadFile(expectedDest)
	require.NoError(t, err)
	assert.Equal(t, "RAW-UNCROPPED-MASTER-BYTES", string(gotBytes),
		"Favorites must copy the raw uncropped master, never the baked fitted derivative")

	// Also verify fallback when img.FilePath is empty (looks up sibling wallpaper_downloads dir)
	masterPath2 := filepath.Join(downloadsDir, "Rijksmuseum_200108369.png")
	require.NoError(t, os.WriteFile(masterPath2, []byte("RAW-PNG-MASTER"), 0644))
	require.NoError(t, p.AddFavorite(provider.Image{
		ID:       "Rijksmuseum_200108369",
		Provider: "Rijksmuseum",
		FilePath: "",
	}))
	expectedDest2 := filepath.Join(favRoot, "Rijksmuseum_200108369.png")
	require.Eventually(t, func() bool {
		b, err := os.ReadFile(expectedDest2)
		return err == nil && string(b) == "RAW-PNG-MASTER"
	}, 2*time.Second, 25*time.Millisecond)

	// macOS layout: favRoot lives under ~/Library/Application Support/Spice/favorite_images
	// while wallpaper_downloads lives under config.GetWorkingDir()/wallpaper_downloads (~/Library/Caches/spice/wallpaper_downloads)
	macAppSupportFavRoot := filepath.Join(t.TempDir(), "Application Support", "Spice", "favorite_images")
	workDownloadsDir := filepath.Join(config.GetWorkingDir(), "wallpaper_downloads")
	require.NoError(t, os.MkdirAll(workDownloadsDir, 0755))
	macSplitMaster := filepath.Join(workDownloadsDir, "TestMacSplit_987654.jpg")
	require.NoError(t, os.WriteFile(macSplitMaster, []byte("MAC-SPLIT-CACHE-MASTER"), 0644))
	t.Cleanup(func() { _ = os.Remove(macSplitMaster) })

	pMac := NewProvider(&wallpaper.Config{})
	pMac.SetTestConfig("localhost:0", macAppSupportFavRoot)
	defer pMac.Close()
	require.NoError(t, pMac.AddFavorite(provider.Image{
		ID:       "TestMacSplit_987654",
		Provider: "MetMuseum",
		FilePath: "", // Empty FilePath forces directory candidate lookup across split AppSupport vs Caches roots
	}))
	expectedMacDest := filepath.Join(macAppSupportFavRoot, "TestMacSplit_987654.jpg")
	require.Eventually(t, func() bool {
		b, err := os.ReadFile(expectedMacDest)
		return err == nil && string(b) == "MAC-SPLIT-CACHE-MASTER"
	}, 2*time.Second, 25*time.Millisecond, "Favorites must locate raw master in config.GetWorkingDir()/wallpaper_downloads when AppSupport and Caches directories differ (macOS)")
}

func TestAddFavorite_FallsBackToFilePathForLocalFolderImage(t *testing.T) {
	tempDir := t.TempDir()
	favRoot := filepath.Join(tempDir, "favorite_images")
	personalDir := filepath.Join(tempDir, "my_photos")
	require.NoError(t, os.MkdirAll(personalDir, 0755))

	personalPhoto := filepath.Join(personalDir, "family_trip.jpg")
	require.NoError(t, os.WriteFile(personalPhoto, []byte("PERSONAL-LOCAL-PHOTO"), 0644))

	p := NewProvider(&wallpaper.Config{})
	p.SetTestConfig("localhost:0", favRoot)
	defer p.Close()

	require.NoError(t, p.AddFavorite(provider.Image{
		ID:       "LocalFolder_my_photos_family_trip",
		Provider: "LocalFolder",
		FilePath: personalPhoto,
	}))

	dest := filepath.Join(favRoot, "family_trip.jpg")
	require.Eventually(t, func() bool {
		b, err := os.ReadFile(dest)
		return err == nil && string(b) == "PERSONAL-LOCAL-PHOTO"
	}, 2*time.Second, 25*time.Millisecond)
}

func TestRemoveFavorite_StripsFavoritesCollectionPrefix(t *testing.T) {
	tempDir := t.TempDir()
	favRoot := filepath.Join(tempDir, "favorite_images")
	downloadsDir := filepath.Join(tempDir, "wallpaper_downloads")
	require.NoError(t, os.MkdirAll(downloadsDir, 0755))

	masterPath := filepath.Join(downloadsDir, "ArtInstituteChicago_64729.jpg")
	require.NoError(t, os.WriteFile(masterPath, []byte("RAW-AIC"), 0644))

	p := NewProvider(&wallpaper.Config{})
	p.SetTestConfig("localhost:0", favRoot)
	defer p.Close()

	require.NoError(t, p.AddFavorite(provider.Image{
		ID:          "ArtInstituteChicago_64729",
		Provider:    "ArtInstituteChicago",
		FilePath:    masterPath,
		Attribution: "AIC Masterpiece",
	}))

	savedFav := filepath.Join(favRoot, "ArtInstituteChicago_64729.jpg")
	require.Eventually(t, func() bool {
		_, err := os.Stat(savedFav)
		return err == nil
	}, 2*time.Second, 25*time.Millisecond)

	// Prefixed Favorites-provider copy must be recognized by IsFavorited AND cleanly deleted by RemoveFavorite
	prefixedImg := provider.Image{
		ID:       "LocalFolder_favorite_images_ArtInstituteChicago_64729",
		Provider: "Favorites",
		FilePath: filepath.Join(downloadsDir, "fitted", "3440x1440", "LocalFolder_favorite_images_ArtInstituteChicago_64729.jpg"),
	}
	assert.True(t, p.IsFavorited(prefixedImg), "IsFavorited must recognize canonical ID behind LocalFolder_favorite_images_ prefix")

	require.NoError(t, p.RemoveFavorite(prefixedImg))
	assert.False(t, p.IsFavorited(provider.Image{ID: "ArtInstituteChicago_64729"}))

	require.Eventually(t, func() bool {
		_, err := os.Stat(savedFav)
		return os.IsNotExist(err)
	}, 2*time.Second, 25*time.Millisecond, "Unfavoriting via prefixed Favorites entry must delete underlying file in favorite_images")
}

func TestProviderMetadataAndPanelsCoverage(t *testing.T) {
	cfg := &wallpaper.Config{
		Preferences: stubPrefs{},
	}
	p := NewProvider(cfg)
	favDir := t.TempDir()
	p.SetTestConfig("localhost:0", favDir)
	defer p.Close()

	assert.Equal(t, "Favorites", p.ID())
	assert.NotEmpty(t, p.GetProviderIcon())
	assert.Contains(t, p.GetFavoritesDisplayName(), "❤️")
	assert.Equal(t, provider.TypePersonal, p.Type())
	assert.Equal(t, provider.AttributionBy, p.GetAttributionType())
	assert.False(t, p.SupportsUserQueries())
	assert.Equal(t, wallpaper.FavoritesQueryID, p.GetSourceQueryID())

	img := provider.Image{ID: "x"}
	enriched, err := p.EnrichImage(context.Background(), img)
	require.NoError(t, err)
	assert.Equal(t, img, enriched)

	// Empty folder (or metadata/.DS_Store/subdir only) short-circuits FetchImages with 0 items
	require.NoError(t, os.MkdirAll(filepath.Join(favDir, "subdir"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(favDir, ".DS_Store"), []byte("x"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(favDir, "metadata.json"), []byte("{}"), 0644))
	items, err := p.FetchImages(context.Background(), "", 1)
	require.NoError(t, err)
	assert.Empty(t, items)

	settingsPanel := p.CreateSettingsPanel(nil)
	require.NotNil(t, settingsPanel)
	assert.NotEmpty(t, settingsPanel.Sections)

	queryPanel := p.CreateQueryPanel(nil, "")
	require.NotNil(t, queryPanel)
	require.NotEmpty(t, queryPanel.Sections)
	ql, ok := queryPanel.Sections[0].Items[0].(schema.QueryListItem)
	require.True(t, ok)

	// Empty queries auto-registers default Personal Collection query
	queries := ql.GetQueries()
	require.Len(t, queries, 1)
	assert.Equal(t, wallpaper.FavoritesQueryID, queries[0].ID)
	assert.NoError(t, ql.RemoveQuery(queries[0].ID))
	displayURL := ql.GetDisplayURL(queries[0])
	require.NotNil(t, displayURL)
	assert.Equal(t, "file", displayURL.Scheme)
}

func TestMigrateOldFavoritesAndFallbacks(t *testing.T) {
	fakeTmp := t.TempDir()
	t.Setenv("TMP", fakeTmp)
	t.Setenv("TEMP", fakeTmp)
	t.Setenv("TMPDIR", fakeTmp)

	oldFavDir := filepath.Join(fakeTmp, "spice", wallpaper.FavoritesCollection)
	require.NoError(t, os.MkdirAll(oldFavDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(oldFavDir, "migrated_1.jpg"), []byte("MIGRATED-1"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(oldFavDir, "already_there.jpg"), []byte("OLD-DUP"), 0644))

	newFavDir := filepath.Join(t.TempDir(), wallpaper.FavoritesCollection)
	require.NoError(t, os.MkdirAll(newFavDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(newFavDir, "already_there.jpg"), []byte("NEW-EXISTING"), 0644))

	p := &Provider{
		cfg:          &wallpaper.Config{},
		rootDir:      newFavDir,
		favMap:       make(map[string]bool),
		jobChan:      make(chan favJob, 10),
		stopChan:     make(chan struct{}),
		maxFavorites: 10,
	}
	p.migrateOldFavorites()

	migratedBytes, err := os.ReadFile(filepath.Join(newFavDir, "migrated_1.jpg"))
	require.NoError(t, err)
	assert.Equal(t, "MIGRATED-1", string(migratedBytes))

	existingBytes, err := os.ReadFile(filepath.Join(newFavDir, "already_there.jpg"))
	require.NoError(t, err)
	assert.Equal(t, "NEW-EXISTING", string(existingBytes), "Existing destination file must not be overwritten")

	// Exercise findFavoriteFilename glob fallback (no metadata.json) and filepath fallback (no file on disk)
	assert.Equal(t, "migrated_1.jpg", p.findFavoriteFilename(newFavDir, "migrated_1", ""))
	assert.Equal(t, "ghost_art.png", p.findFavoriteFilename(newFavDir, "ghost_art", "/cache/LocalFolder_favorite_images_ghost_art.png"))

	// Exercise corrupted metadata.json self-healing in updateFavoriteMetadata
	require.NoError(t, os.WriteFile(filepath.Join(newFavDir, "metadata.json"), []byte("{not-valid-json"), 0644))
	require.NoError(t, p.updateFavoriteMetadata(newFavDir, "migrated_1.jpg", provider.Image{
		Provider:       "LocalFolder",
		SourceProvider: "ClevelandMuseum",
		SourceID:       "ClevelandMuseum_135428",
		Attribution:    "Artist",
		ViewURL:        "https://example.org",
		Title:          "Romaine Lacaux",
		Artist:         "Pierre-Auguste Renoir",
		Year:           "1864",
		Description:    "Oil on canvas.",
	}))

	// Verify rich metadata persisted into metadata.json
	rawMeta, err := os.ReadFile(filepath.Join(newFavDir, "metadata.json"))
	require.NoError(t, err)
	assert.Contains(t, string(rawMeta), `"source_provider": "ClevelandMuseum"`)
	assert.Contains(t, string(rawMeta), `"source_id": "ClevelandMuseum_135428"`)
	assert.Contains(t, string(rawMeta), `"title": "Romaine Lacaux"`)
	assert.Contains(t, string(rawMeta), `"artist": "Pierre-Auguste Renoir"`)
	assert.Contains(t, string(rawMeta), `"year": "1864"`)
	assert.Contains(t, string(rawMeta), `"description": "Oil on canvas."`)

	// Verify resolveSourcePath resolves .webp Masters too
	dlDir := filepath.Join(filepath.Dir(newFavDir), "wallpaper_downloads")
	require.NoError(t, os.MkdirAll(dlDir, 0755))
	webpMaster := filepath.Join(dlDir, "ClevelandMuseum_999.webp")
	require.NoError(t, os.WriteFile(webpMaster, []byte("RIFFwebp"), 0644))
	resolvedPath, resolvedName := p.resolveSourcePath(provider.Image{
		ID:       "ClevelandMuseum_999",
		FilePath: filepath.Join(dlDir, "fitted", "quality", "standard", "1920x1080", "ClevelandMuseum_999.jpg"),
	})
	assert.Equal(t, webpMaster, resolvedPath)
	assert.Equal(t, "ClevelandMuseum_999.webp", resolvedName)

	// Exercise FetchImages error branches (non-200 and malformed JSON)
	statusCode := http.StatusInternalServerError
	body := `not-json`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()
	p.apiHost = ts.URL[len("http://"):]

	_, err = p.FetchImages(context.Background(), "", 1)
	assert.ErrorContains(t, err, "status: 500")

	statusCode = http.StatusOK
	_, err = p.FetchImages(context.Background(), "", 1)
	assert.Error(t, err)

	// Missing source file in addFavoriteInternal and non-existent rootDir in hasLocalImages / FetchImages client error
	p.addFavoriteInternal(provider.Image{ID: "missing_src", FilePath: filepath.Join(newFavDir, "does_not_exist.jpg")})
	p.rootDir = filepath.Join(newFavDir, "non_existent_dir")
	p.apiHost = "127.0.0.1:1"
	_, err = p.FetchImages(context.Background(), "", 1)
	assert.Error(t, err)
	close(p.jobChan)
	p.runWorker()
}
