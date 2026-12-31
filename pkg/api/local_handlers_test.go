package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLocalHandler_Attribution(t *testing.T) {
	// Setup temporary directory structure
	tempDir := t.TempDir()

	// Create "google_photos" namespace
	gpPath := filepath.Join(tempDir, "google_photos")
	setupCollection(t, gpPath, "gp_col_1", "Vacation", "Alice")

	// Create "other_provider" namespace
	otherPath := filepath.Join(tempDir, "other_provider")
	setupCollection(t, otherPath, "op_col_1", "Vacation", "Bob")

	// Setup Server
	s := NewServer()
	s.RegisterNamespace("google_photos", gpPath)
	s.RegisterNamespace("other_provider", otherPath)
	handler := s.Handler()

	// Test case 1: "google_photos" should suppress author in attribution
	reqGP := httptest.NewRequest("GET", "/local/google_photos/gp_col_1/images?page=1", nil)
	wGP := httptest.NewRecorder()
	handler.ServeHTTP(wGP, reqGP)

	assert.Equal(t, http.StatusOK, wGP.Code)
	var imagesGP []LocalImage
	err := json.Unmarshal(wGP.Body.Bytes(), &imagesGP)
	assert.NoError(t, err)
	assert.NotEmpty(t, imagesGP)
	// Expected: "Vacation" (Author "Alice" suppressed)
	assert.Equal(t, "Vacation", imagesGP[0].Attribution, "Google Photos should suppress author name")

	// Test case 2: "other_provider" should include author
	reqOther := httptest.NewRequest("GET", "/local/other_provider/op_col_1/images?page=1", nil)
	wOther := httptest.NewRecorder()
	handler.ServeHTTP(wOther, reqOther)

	assert.Equal(t, http.StatusOK, wOther.Code)
	var imagesOther []LocalImage
	err = json.Unmarshal(wOther.Body.Bytes(), &imagesOther)
	assert.NoError(t, err)
	assert.NotEmpty(t, imagesOther)
	// Expected: "Vacation (by Bob)"
	assert.Equal(t, "Vacation (by Bob)", imagesOther[0].Attribution, "Standard provider should show full attribution")
}

func setupCollection(t *testing.T, rootPath, colID, desc, author string) {
	colPath := filepath.Join(rootPath, colID)
	err := os.MkdirAll(colPath, 0755)
	assert.NoError(t, err)

	// Create dummy entries
	// G306: Expect WriteFile permissions to be 0600
	err = os.WriteFile(filepath.Join(colPath, "image1.jpg"), []byte("fake image content"), 0600)
	assert.NoError(t, err)
	err = os.WriteFile(filepath.Join(colPath, "image2.png"), []byte("fake image content"), 0600)
	assert.NoError(t, err)

	// Create metadata.json
	meta := map[string]interface{}{
		"id":          colID,
		"description": desc,
		"author":      author,
	}
	f, err := os.Create(filepath.Join(colPath, "metadata.json"))
	assert.NoError(t, err)
	defer f.Close()
	err = json.NewEncoder(f).Encode(meta)
	assert.NoError(t, err)
}

func TestLocalHandler_Security_Direct(t *testing.T) {
	// Setup
	tempDir := t.TempDir()
	gpPath := filepath.Join(tempDir, "google_photos")
	setupCollection(t, gpPath, "safe_col", "Safe", "Alice")
	s := NewServer()
	s.RegisterNamespace("google_photos", gpPath)

	tests := []struct {
		name       string
		path       string // Raw path to simulate bypass of ServerMux cleaning or RawPath usage
		wantStatus int
	}{
		{
			name:       "Valid Asset",
			path:       "/local/google_photos/safe_col/assets/image1.jpg",
			wantStatus: http.StatusOK,
		},
		{
			name:       "Path Traversal to Root",
			path:       "/local/google_photos/../safe_col/assets/image1.jpg",
			wantStatus: http.StatusBadRequest, // Blocked by collectionID strict check
		},
		{
			name:       "Collection Traversal",
			path:       "/local/google_photos/../gp_col_out/assets/test.jpg",
			wantStatus: http.StatusBadRequest, // Blocked by collectionID strict check
		},
		{
			name:       "Filename Traversal",
			path:       "/local/google_photos/safe_col/assets/../metadata.json",
			wantStatus: http.StatusBadRequest, // Blocked by specialized filename check in handleLocalAsset
		},
		{
			name:       "Filename with Windows Separator",
			path:       "/local/google_photos/safe_col/assets/foo\\bar.jpg",
			wantStatus: http.StatusBadRequest, // Blocked by filename check
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tt.path, nil)
			// Manually set RequestURI/URL.Path to ensure it's not cleaned by NewRequest if possible,
			// though NewRequest parses it.
			// We can manually invoke handleLocal which uses r.URL.Path
			// For specific ".." testing, we might need to rely on the fact we are passing it directly to split.

			w := httptest.NewRecorder()
			// Direct call to bypass ServeMux cleaning for testing handler resilience
			s.handleLocal(w, req)

			if w.Code != tt.wantStatus {
				t.Errorf("path %q: got status %d, want %d Body: %s", tt.path, w.Code, tt.wantStatus, w.Body.String())
			}
		})
	}
}

func TestLocalHandler_Pagination(t *testing.T) {
	// Setup
	tempDir := t.TempDir()
	gpPath := filepath.Join(tempDir, "listing_test")
	colPath := filepath.Join(gpPath, "many_images")
	err := os.MkdirAll(colPath, 0755)
	assert.NoError(t, err)

	// Create 10 images: img0.jpg -> img9.jpg
	for i := 0; i < 10; i++ {
		fname := fmt.Sprintf("img%d.jpg", i)
		err = os.WriteFile(filepath.Join(colPath, fname), []byte("fake"), 0600)
		assert.NoError(t, err)
	}

	s := NewServer()
	s.RegisterNamespace("listing_test", gpPath)
	handler := s.Handler()

	// Page 1, PerPage 4 -> should get img0, img1, img2, img3
	req1 := httptest.NewRequest("GET", "/local/listing_test/many_images/images?page=1&per_page=4", nil)
	w1 := httptest.NewRecorder()
	handler.ServeHTTP(w1, req1)

	assert.Equal(t, http.StatusOK, w1.Code)
	var images1 []LocalImage
	err = json.Unmarshal(w1.Body.Bytes(), &images1)
	assert.NoError(t, err)
	assert.Len(t, images1, 4)
	assert.Equal(t, "LocalFolder_many_images_img0", images1[0].ID)
	assert.Equal(t, "LocalFolder_many_images_img3", images1[3].ID)

	// Page 2, PerPage 4 -> should get img4, img5, img6, img7
	req2 := httptest.NewRequest("GET", "/local/listing_test/many_images/images?page=2&per_page=4", nil)
	w2 := httptest.NewRecorder()
	handler.ServeHTTP(w2, req2)

	assert.Equal(t, http.StatusOK, w2.Code)
	var images2 []LocalImage
	err = json.Unmarshal(w2.Body.Bytes(), &images2)
	assert.NoError(t, err)
	assert.Len(t, images2, 4)
	assert.Equal(t, "LocalFolder_many_images_img4", images2[0].ID)

	// Page 3, PerPage 4 -> should get img8, img9 (only 2 left)
	req3 := httptest.NewRequest("GET", "/local/listing_test/many_images/images?page=3&per_page=4", nil)
	w3 := httptest.NewRecorder()
	handler.ServeHTTP(w3, req3)

	assert.Equal(t, http.StatusOK, w3.Code)
	var images3 []LocalImage
	err = json.Unmarshal(w3.Body.Bytes(), &images3)
	assert.NoError(t, err)
	assert.Len(t, images3, 2)
	assert.Equal(t, "LocalFolder_many_images_img8", images3[0].ID)
	assert.Equal(t, "LocalFolder_many_images_img9", images3[1].ID)

	// Page 4 -> Empty
	req4 := httptest.NewRequest("GET", "/local/listing_test/many_images/images?page=4&per_page=4", nil)
	w4 := httptest.NewRecorder()
	handler.ServeHTTP(w4, req4)

	assert.Equal(t, http.StatusOK, w4.Code)
	var images4 []LocalImage
	err = json.Unmarshal(w4.Body.Bytes(), &images4)
	assert.NoError(t, err)
	assert.Len(t, images4, 0)
}

func TestLocalHandler_RichSidecarMetadataAndLegacyCompat(t *testing.T) {
	tempDir := t.TempDir()
	colPath := filepath.Join(tempDir, "local_folders", "renoir_col")
	assert.NoError(t, os.MkdirAll(colPath, 0755))

	assert.NoError(t, os.WriteFile(filepath.Join(colPath, "ClevelandMuseum_135428.jpg"), []byte("img1"), 0600))
	assert.NoError(t, os.WriteFile(filepath.Join(colPath, "legacy_string.jpg"), []byte("img2"), 0600))
	assert.NoError(t, os.WriteFile(filepath.Join(colPath, "partial_meta.png"), []byte("img3"), 0600))

	meta := map[string]interface{}{
		"description": "Renoir Paintings (AI Added)",
		"files": map[string]interface{}{
			"ClevelandMuseum_135428.jpg": map[string]interface{}{
				"attribution":     "Pierre-Auguste Renoir - Romaine Lacaux",
				"product_url":     "https://www.clevelandart.org/art/1942.1065",
				"title":           "Romaine Lacaux",
				"artist":          "Pierre-Auguste Renoir",
				"year":            "1864",
				"description":     "Oil on canvas portrait of Romaine Lacaux.",
				"source_provider": "ClevelandMuseum",
				"source_id":       "ClevelandMuseum_135428",
			},
			"legacy_string.jpg": "https://example.org/legacy",
			"partial_meta.png": map[string]interface{}{
				"attribution": "Partial Artist",
				"product_url": "https://example.org/partial",
			},
		},
	}
	rawMeta, err := json.Marshal(meta)
	assert.NoError(t, err)
	assert.NoError(t, os.WriteFile(filepath.Join(colPath, "metadata.json"), rawMeta, 0600))

	s := NewServer()
	s.RegisterNamespace("local_folders", filepath.Join(tempDir, "local_folders"))
	req := httptest.NewRequest("GET", "/local/local_folders/renoir_col/images?page=1", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var images []LocalImage
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &images))
	assert.Len(t, images, 3)

	byID := make(map[string]LocalImage, len(images))
	for _, img := range images {
		byID[img.ID] = img
	}

	rich := byID["LocalFolder_renoir_col_ClevelandMuseum_135428"]
	assert.Equal(t, "Pierre-Auguste Renoir - Romaine Lacaux", rich.Attribution)
	assert.Equal(t, "https://www.clevelandart.org/art/1942.1065", rich.ProductURL)
	assert.Equal(t, "Romaine Lacaux", rich.Title)
	assert.Equal(t, "Pierre-Auguste Renoir", rich.Artist)
	assert.Equal(t, "1864", rich.Year)
	assert.Equal(t, "Oil on canvas portrait of Romaine Lacaux.", rich.Description)
	assert.Equal(t, "ClevelandMuseum", rich.SourceProvider)
	assert.Equal(t, "ClevelandMuseum_135428", rich.SourceID)

	legacy := byID["LocalFolder_renoir_col_legacy_string"]
	assert.Equal(t, "https://example.org/legacy", legacy.ProductURL)
	assert.Equal(t, "Renoir Paintings (AI Added)", legacy.Attribution)
	assert.Empty(t, legacy.Title)

	partial := byID["LocalFolder_renoir_col_partial_meta"]
	assert.Equal(t, "Partial Artist", partial.Attribution)
	assert.Equal(t, "https://example.org/partial", partial.ProductURL)
	assert.Empty(t, partial.Artist)
}

func TestLocalHandler_AttributionBranches(t *testing.T) {
	tempDir := t.TempDir()

	gpPath := filepath.Join(tempDir, "google_photos")
	otherPath := filepath.Join(tempDir, "other_provider")
	localPath := filepath.Join(tempDir, "local_folders")
	favPath := filepath.Join(tempDir, "favorites")

	// 1. Description-only metadata
	setupCollection(t, otherPath, "desc_only", "Only Description", "")
	// 2. Author-only metadata: suppressed on google_photos (falling back to collectionID), "by Author" elsewhere
	setupCollection(t, gpPath, "gp_author_only", "", "Alice")
	setupCollection(t, otherPath, "op_author_only", "", "Bob")

	// 3. Missing metadata.json on local_folders vs favorites
	noMetaLocal := filepath.Join(localPath, "MyFolder")
	assert.NoError(t, os.MkdirAll(noMetaLocal, 0755))
	assert.NoError(t, os.WriteFile(filepath.Join(noMetaLocal, "img1.jpg"), []byte("img"), 0600))

	noMetaFav := filepath.Join(favPath, "fav_col")
	assert.NoError(t, os.MkdirAll(noMetaFav, 0755))
	assert.NoError(t, os.WriteFile(filepath.Join(noMetaFav, "img1.jpg"), []byte("img"), 0600))

	s := NewServer()
	s.RegisterNamespace("google_photos", gpPath)
	s.RegisterNamespace("other_provider", otherPath)
	s.RegisterNamespace("local_folders", localPath)
	s.RegisterNamespace("favorites", favPath)
	h := s.Handler()

	fetchAttr := func(url string) string {
		t.Helper()
		req := httptest.NewRequest("GET", url, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
		var imgs []LocalImage
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &imgs))
		assert.NotEmpty(t, imgs)
		return imgs[0].Attribution
	}

	assert.Equal(t, "Only Description", fetchAttr("/local/other_provider/desc_only/images?page=1"))
	assert.Equal(t, "gp_author_only", fetchAttr("/local/google_photos/gp_author_only/images?page=1"))
	assert.Equal(t, "by Bob", fetchAttr("/local/other_provider/op_author_only/images?page=1"))
	assert.Equal(t, "MyFolder", fetchAttr("/local/local_folders/MyFolder/images?page=1"))
	assert.Equal(t, "", fetchAttr("/local/favorites/fav_col/images?page=1"))
}
