package favorites

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

//go:embed Favorites.png
var iconData []byte

const (
	ProviderName = "Favorites"
)

type favJobType int

const (
	jobAdd favJobType = iota
	jobRemove
)

type favJob struct {
	jobType favJobType
	img     provider.Image
}

type Provider struct {
	cfg     *wallpaper.Config
	apiHost string
	rootDir string

	mu           sync.RWMutex
	favMap       map[string]bool
	jobChan      chan favJob
	stopChan     chan struct{}
	maxFavorites int
}

func init() {
	wallpaper.RegisterProvider(ProviderName, func(cfg *wallpaper.Config, client *http.Client) provider.ImageProvider {
		return NewProvider(cfg)
	})
}

func NewProvider(cfg *wallpaper.Config) *Provider {
	p := &Provider{
		cfg:          cfg,
		apiHost:      "127.0.0.1:49452",
		rootDir:      filepath.Join(config.GetAppDir(), wallpaper.FavoritesCollection),
		favMap:       make(map[string]bool),
		jobChan:      make(chan favJob, 100),
		stopChan:     make(chan struct{}),
		maxFavorites: wallpaper.MaxFavoritesLimit,
	}
	p.migrateOldFavorites()
	p.loadInitialMetadata()
	go p.runWorker()
	return p
}

// SetTestConfig allows tests to override internal paths and hosts
func (p *Provider) SetTestConfig(host, rootDir string) {
	p.apiHost = host
	p.rootDir = rootDir
	// Reload metadata from new rootDir
	p.mu.Lock()
	p.favMap = make(map[string]bool)
	p.mu.Unlock()
	p.loadInitialMetadata()
}

func (p *Provider) migrateOldFavorites() {
	oldDir := filepath.Join(os.TempDir(), "spice", wallpaper.FavoritesCollection)
	if _, err := os.Stat(oldDir); os.IsNotExist(err) {
		return
	}

	// Ensure new directory exists
	if err := os.MkdirAll(p.rootDir, 0755); err != nil {
		log.Printf("[Favorites] Migration error: failed to create new directory %s: %v", p.rootDir, err)
		return
	}

	entries, err := os.ReadDir(oldDir)
	if err != nil {
		log.Printf("[Favorites] Migration error: failed to read old directory %s: %v", oldDir, err)
		return
	}

	if len(entries) == 0 {
		return
	}

	log.Printf("[Favorites] Migrating %d entries from %s to %s...", len(entries), oldDir, p.rootDir)

	for _, entry := range entries {
		oldPath := filepath.Join(oldDir, entry.Name())
		newPath := filepath.Join(p.rootDir, entry.Name())

		// Check if destination already exists to avoid overwriting or errors
		if _, err := os.Stat(newPath); err == nil {
			log.Debugf("[Favorites] Migration: skipping %s as it already exists in target", entry.Name())
			continue
		}

		if err := os.Rename(oldPath, newPath); err != nil {
			log.Printf("[Favorites] Migration error: failed to move %s: %v", entry.Name(), err)
			// Fallback: copy and delete if rename fails (e.g. cross-device)
			if err := p.copyFile(oldPath, newPath); err == nil {
				os.Remove(oldPath)
			}
		}
	}

	// Attempt to remove the old directory if empty
	if entries, err := os.ReadDir(oldDir); err == nil && len(entries) == 0 {
		if err := os.Remove(oldDir); err != nil {
			log.Debugf("[Favorites] Migration: could not remove empty old directory: %v", err)
		}
	}
}

func (p *Provider) ID() string {
	return "Favorites"
}

func (p *Provider) Name() string {
	return i18n.T("Favorites")
}

func (p *Provider) GetProviderIcon() interface{} {
	return iconData
}

func (p *Provider) GetFavoritesDisplayName() string {
	return "❤️  " + i18n.T("Personal Favorites")
}

func (p *Provider) Type() provider.ProviderType {
	return provider.TypePersonal
}

func (p *Provider) GetAttributionType() provider.AttributionType {
	return provider.AttributionBy
}

func (p *Provider) SupportsUserQueries() bool {
	return false
}

func (p *Provider) Title() string {
	return "Favorites"
}

func (p *Provider) HomeURL() string {
	absPath, err := filepath.Abs(p.rootDir)
	if err != nil {
		log.Printf("Failed to resolve favorites dir: %v", err)
		return ""
	}

	// Ensure cross-platform URI slashes
	slashPath := filepath.ToSlash(absPath)

	// Windows absolute paths need a leading slash for a valid file URI path
	if runtime.GOOS == "windows" && !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}

	u := &url.URL{
		Scheme: "file",
		Path:   slashPath,
	}
	return u.String()
}

func (p *Provider) ParseURL(webURL string) (string, error) {
	if webURL == wallpaper.FavoritesQueryID {
		return webURL, nil
	}
	return "", fmt.Errorf("invalid favorites URL")
}

func (p *Provider) EnrichImage(ctx context.Context, img provider.Image) (provider.Image, error) {
	return img, nil
}

func canonicalFavoriteID(id string) string {
	prefix := wallpaper.LocalFolderProviderID + "_" + wallpaper.FavoritesCollection + "_"
	return strings.TrimPrefix(id, prefix)
}

func (p *Provider) IsFavorited(img provider.Image) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.favMap[canonicalFavoriteID(img.ID)]
}

func (p *Provider) loadInitialMetadata() {
	p.mu.Lock()
	defer p.mu.Unlock()

	favDir := p.rootDir
	if _, err := os.Stat(favDir); os.IsNotExist(err) {
		return
	}

	metaFile := filepath.Join(favDir, "metadata.json")
	var meta map[string]interface{}
	if f, err := os.ReadFile(metaFile); err == nil {
		if err := json.Unmarshal(f, &meta); err == nil {
			if filesMeta, ok := meta["files"].(map[string]interface{}); ok {
				for filename := range filesMeta {
					// ID is filename without extension
					id := strings.TrimSuffix(filename, filepath.Ext(filename))
					p.favMap[id] = true
				}
			}
		}
	}

	p.cleanOrphanMetadata(favDir, meta, metaFile)
}

func (p *Provider) cleanOrphanMetadata(favDir string, meta map[string]interface{}, metaFile string) {
	// Validate favMap against actual files on disk.
	// If metadata says a file is favorited but the image doesn't exist, clean it up.
	orphans := []string{}
	for id := range p.favMap {
		matches, _ := filepath.Glob(filepath.Join(favDir, id+".*"))
		// Filter out .json files from matches
		hasImage := false
		for _, m := range matches {
			ext := strings.ToLower(filepath.Ext(m))
			if ext != ".json" {
				hasImage = true
				break
			}
		}
		if !hasImage {
			orphans = append(orphans, id)
		}
	}
	if len(orphans) > 0 {
		// Clean in-memory favMap
		for _, id := range orphans {
			log.Printf("[Favorites] Orphan in metadata: %s has no file on disk. Removing.", id)
			delete(p.favMap, id)
		}

		// Clean metadata.json on disk so orphans don't accumulate
		if filesMeta, ok := meta["files"].(map[string]interface{}); ok {
			for _, id := range orphans {
				// Find and remove the filename entry matching this orphan ID
				for filename := range filesMeta {
					if strings.TrimSuffix(filename, filepath.Ext(filename)) == id {
						delete(filesMeta, filename)
						break
					}
				}
			}
			if data, err := json.MarshalIndent(meta, "", "  "); err == nil {
				_ = os.WriteFile(metaFile, data, 0600)
			}
		}
	}
}

func (p *Provider) runWorker() {
	for {
		select {
		case <-p.stopChan:
			return
		case job, ok := <-p.jobChan:
			if !ok {
				return
			}
			switch job.jobType {
			case jobAdd:
				p.addFavoriteInternal(job.img)
			case jobRemove:
				p.removeFavoriteInternal(job.img)
			}
		}
	}
}

// Close stops the worker goroutine. Safe to call multiple times.
func (p *Provider) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.stopChan:
		// Already closed
	default:
		close(p.stopChan)
	}
}

// SetTestMaxFavorites allows tests to override the FIFO eviction limit.
func (p *Provider) SetTestMaxFavorites(n int) {
	p.maxFavorites = n
}

func (p *Provider) GetSourceQueryID() string {
	return wallpaper.FavoritesQueryID
}

func (p *Provider) AddFavorite(img provider.Image) error {
	canonID := canonicalFavoriteID(img.ID)
	p.mu.Lock()
	p.favMap[canonID] = true
	p.mu.Unlock()

	p.jobChan <- favJob{jobType: jobAdd, img: img}
	return nil
}

func (p *Provider) resolveSourcePath(img provider.Image) (string, string) {
	canonID := canonicalFavoriteID(img.ID)
	if canonID != "" {
		var candidateDirs []string
		if img.FilePath != "" {
			slashPath := filepath.ToSlash(img.FilePath)
			fittedMarker := "/" + wallpaper.FittedRootDir + "/"
			if idx := strings.Index(slashPath, fittedMarker); idx > 0 {
				candidateDirs = append(candidateDirs, filepath.FromSlash(slashPath[:idx]))
			}
		}
		if p.rootDir != "" {
			candidateDirs = append(candidateDirs, filepath.Join(filepath.Dir(p.rootDir), "wallpaper_downloads"))
		}
		if workDir := config.GetWorkingDir(); workDir != "" {
			candidateDirs = append(candidateDirs, filepath.Join(workDir, "wallpaper_downloads"))
		}

		exts := []string{".jpg", ".jpeg", ".png", ".webp"}
		if curExt := strings.ToLower(filepath.Ext(img.FilePath)); curExt != "" {
			exts = append([]string{curExt}, exts...)
		}

		for _, dir := range candidateDirs {
			for _, ext := range exts {
				candidate := filepath.Join(dir, canonID+ext)
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
					return candidate, filepath.Base(candidate)
				}
			}
		}
	}

	return img.FilePath, filepath.Base(img.FilePath)
}

func (p *Provider) addFavoriteInternal(img provider.Image) {
	favDir := p.rootDir
	if err := os.MkdirAll(favDir, 0755); err != nil {
		log.Printf("failed to create favorites directory: %v", err)
		return
	}

	srcPath, filename := p.resolveSourcePath(img)
	destPath := filepath.Join(favDir, filename)

	if err := p.pruneOldestFavorite(favDir); err != nil {
		log.Printf("Failed to prune favorites: %v", err)
	}

	if err := p.copyFile(srcPath, destPath); err != nil {
		log.Printf("failed to copy favorite: %v", err)
		return
	}

	if err := p.updateFavoriteMetadata(favDir, filename, img); err != nil {
		log.Printf("Failed to update favorites metadata: %v", err)
	}
}

func (p *Provider) findOldestFavorite(favDir string) string {
	entries, err := os.ReadDir(favDir)
	if err != nil {
		return ""
	}

	var images []os.DirEntry
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) != ".json" {
			images = append(images, e)
		}
	}

	if len(images) < p.maxFavorites {
		return ""
	}

	var oldest string
	var oldestTime time.Time
	first := true
	for _, entry := range images {
		if info, err := os.Stat(filepath.Join(favDir, entry.Name())); err == nil {
			if first || info.ModTime().Before(oldestTime) {
				oldestTime = info.ModTime()
				oldest = entry.Name()
				first = false
			}
		}
	}
	return oldest
}

func (p *Provider) pruneOldestFavorite(favDir string) error {
	oldest := p.findOldestFavorite(favDir)
	if oldest == "" {
		return nil
	}

	// Update favMap BEFORE deleting the file to prevent IsFavorited() returning
	// true for a deleted file (mirrors the add-flow pattern).
	oldestID := strings.TrimSuffix(oldest, filepath.Ext(oldest))
	p.mu.Lock()
	delete(p.favMap, oldestID)
	p.mu.Unlock()

	if err := os.Remove(filepath.Join(favDir, oldest)); err != nil {
		// Re-add to favMap if file deletion fails to maintain consistency
		p.mu.Lock()
		p.favMap[oldestID] = true
		p.mu.Unlock()
		return err
	}

	p.removeMetadataEntry(favDir, oldest)
	log.Printf("FIFO: Removed oldest favorite %s", oldest)
	return nil
}

func (p *Provider) removeMetadataEntry(favDir, filename string) {
	metaFile := filepath.Join(favDir, "metadata.json")
	if f, err := os.ReadFile(metaFile); err == nil {
		var meta map[string]interface{}
		if err := json.Unmarshal(f, &meta); err == nil {
			if filesMeta, ok := meta["files"].(map[string]interface{}); ok {
				if _, exists := filesMeta[filename]; exists {
					delete(filesMeta, filename)
					if data, err := json.MarshalIndent(meta, "", "  "); err == nil {
						_ = os.WriteFile(metaFile, data, 0600)
					}
				}
			}
		}
	}
}

func (p *Provider) copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open source: %w", err)
	}
	defer in.Close()

	out, err := os.Create(dest)
	if err != nil {
		return fmt.Errorf("create dest: %w", err)
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return fmt.Errorf("io.copy: %w", err)
	}
	return nil
}

func (p *Provider) updateFavoriteMetadata(favDir, filename string, img provider.Image) error {
	metaFile := filepath.Join(favDir, "metadata.json")
	var meta map[string]interface{}

	if f, err := os.ReadFile(metaFile); err == nil {
		if err := json.Unmarshal(f, &meta); err != nil {
			// If corrupted, start fresh? Or return error?
			// Starting fresh is safer for user experience.
			meta = make(map[string]interface{})
		}
	} else {
		meta = make(map[string]interface{})
	}

	if meta == nil {
		meta = make(map[string]interface{})
	}

	filesMeta, ok := meta["files"].(map[string]interface{})
	if !ok {
		filesMeta = make(map[string]interface{})
	}

	entry := map[string]string{
		"attribution": img.Attribution,
		"product_url": img.ViewURL,
	}
	if strings.TrimSpace(img.Title) != "" {
		entry["title"] = img.Title
	}
	if strings.TrimSpace(img.Artist) != "" {
		entry["artist"] = img.Artist
	}
	if strings.TrimSpace(img.Year) != "" {
		entry["year"] = img.Year
	}
	if strings.TrimSpace(img.Description) != "" {
		entry["description"] = img.Description
	}
	if srcProv := strings.TrimSpace(img.EffectiveProvider()); srcProv != "" && srcProv != ProviderName {
		entry["source_provider"] = srcProv
	}
	if srcID := strings.TrimSpace(img.EffectiveSourceID()); srcID != "" {
		entry["source_id"] = srcID
	}
	filesMeta[filename] = entry
	meta["files"] = filesMeta

	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(metaFile, data, 0600)
}

func (p *Provider) RemoveFavorite(img provider.Image) error {
	canonID := canonicalFavoriteID(img.ID)
	p.mu.Lock()
	delete(p.favMap, canonID)
	p.mu.Unlock()

	p.jobChan <- favJob{jobType: jobRemove, img: img}
	return nil
}

func (p *Provider) findFavoriteFilename(favDir, imgID, fallbackFilePath string) string {
	canonID := canonicalFavoriteID(imgID)
	var filename string
	metaFile := filepath.Join(favDir, "metadata.json")
	var meta map[string]interface{}

	if f, err := os.ReadFile(metaFile); err == nil {
		if err := json.Unmarshal(f, &meta); err == nil {
			if filesMeta, ok := meta["files"].(map[string]interface{}); ok {
				// Search for filename matching canonical ID
				for k := range filesMeta {
					if strings.TrimSuffix(k, filepath.Ext(k)) == canonID {
						filename = k
						break
					}
				}
			}
		}
	}

	// Fallback if not found in metadata (or metadata missing)
	if filename == "" {
		matches, err := filepath.Glob(filepath.Join(favDir, canonID+".*"))
		if err == nil && len(matches) > 0 {
			filename = filepath.Base(matches[0])
		}
	}

	if filename == "" {
		// Last resort: use the cached filename (stripping collection prefix if present)
		filename = canonicalFavoriteID(filepath.Base(fallbackFilePath))
	}
	return filename
}

func (p *Provider) removeFavoriteInternal(img provider.Image) {
	favDir := p.rootDir
	filename := p.findFavoriteFilename(favDir, img.ID, img.FilePath)

	destPath := filepath.Join(favDir, filename)
	if err := os.Remove(destPath); err != nil && !os.IsNotExist(err) {
		log.Printf("failed to remove favorite file %s: %v", destPath, err)
	}

	p.removeMetadataEntry(favDir, filename)
}

func (p *Provider) hasLocalImages() bool {
	entries, err := os.ReadDir(p.rootDir)
	if err != nil {
		return true // Default to true on error to let HTTP request handle it
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if name == "metadata.json" || name == ".ds_store" {
			continue
		}
		// Check for common image extensions
		if strings.HasSuffix(name, ".jpg") || strings.HasSuffix(name, ".jpeg") ||
			strings.HasSuffix(name, ".png") || strings.HasSuffix(name, ".webp") {
			return true
		}
	}
	return false
}

func (p *Provider) FetchImages(ctx context.Context, apiURL string, page int) ([]provider.Image, error) {
	// Call Local API: /local/favorites/default/images
	// The actual URL built by the system will be local loopback

	// Optimization: Short-circuit if local folder is empty (or only has metadata)
	// This prevents "micro pauses" from unnecessary HTTP requests to the local server
	if !p.hasLocalImages() {
		return []provider.Image{}, nil
	}

	// Construct the local API URL
	host := p.apiHost
	u := fmt.Sprintf("http://%s/local/%s/%s/images?page=%d", host, wallpaper.FavoritesNamespace, wallpaper.FavoritesCollection, page)

	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("local API returned status: %d", resp.StatusCode)
	}

	var respData []struct {
		ID             string `json:"id"`
		URL            string `json:"url"`
		Attribution    string `json:"attribution"`
		ProductURL     string `json:"product_url"`
		Title          string `json:"title"`
		Artist         string `json:"artist"`
		Year           string `json:"year"`
		Description    string `json:"description"`
		SourceProvider string `json:"source_provider"`
		SourceID       string `json:"source_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respData); err != nil {
		return nil, err
	}

	images := make([]provider.Image, len(respData))
	for i, d := range respData {
		images[i] = provider.Image{
			ID:             d.ID,
			Path:           d.URL, // Map local API 'url' to 'Path' (download)
			Attribution:    d.Attribution,
			ViewURL:        d.ProductURL, // Map local API 'product_url' to 'ViewURL'
			Title:          d.Title,
			Artist:         d.Artist,
			Year:           d.Year,
			Description:    d.Description,
			SourceProvider: d.SourceProvider,
			SourceID:       d.SourceID,
			Provider:       ProviderName,
			SourceQueryID:  wallpaper.FavoritesQueryID,
			IsFavorited:    true, // Images from the Favorites provider are, by definition, favorites
		}
	}
	return images, nil
}

// CreateSettingsPanel returns the declarative UI for favorites management.
func (p *Provider) CreateSettingsPanel(_ setting.SettingsManager) *schema.PanelSchema {
	return &schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Title:   i18n.T("Favorites Management"),
				Compact: true,
				Items: []schema.ItemSchema{
					schema.LabelItem{Text: i18n.T("Local favorites are stored persistently in your Spice application folder."), Importance: schema.ImportanceLow},
				},
			},
		},
	}
}

// CreateQueryPanel returns the declarative UI for the favorites list.
func (p *Provider) CreateQueryPanel(sm setting.SettingsManager, _ string) *schema.PanelSchema {
	return &schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Title: i18n.T("Manage Favorites"),
				Items: []schema.ItemSchema{
					schema.QueryListItem{
						GetQueries: func() []schema.Query {
							queries := p.cfg.GetFavoritesQueries()
							if len(queries) == 0 {
								// Ensure at least the default favorites collection exists in config
								_, _ = p.cfg.AddFavoritesQuery(i18n.T("Personal Collection"), wallpaper.FavoritesQueryID, true)
								queries = p.cfg.GetFavoritesQueries()
							}

							res := make([]schema.Query, len(queries))
							for i, q := range queries {
								res[i] = schema.Query{
									ID:             q.ID,
									URL:            q.URL,
									Description:    q.Description,
									Active:         q.Active,
									Managed:        q.Managed,
									TargetMonitors: q.TargetMonitors,
								}
							}
							return res
						},
						EnableQuery:  p.cfg.EnableImageQuery,
						DisableQuery: p.cfg.DisableImageQuery,
						RemoveQuery:  func(_ string) error { return nil }, // Favorites collection is a system query, cannot be removed
						GetDisplayURL: func(q schema.Query) *url.URL {
							u, _ := url.Parse(p.HomeURL())
							return u
						},
					},
				},
			},
		},
	}
}
