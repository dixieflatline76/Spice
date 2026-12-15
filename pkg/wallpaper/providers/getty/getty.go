package getty

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"github.com/piprate/json-gold/ld"

	"github.com/dixieflatline76/Spice/v3/pkg/curation"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

// Provider implements the Getty Museum wallpaper provider.
type Provider struct {
	cfg            *wallpaper.Config
	client         *http.Client
	apiEndpointFmt string

	// JSON-LD Processor
	proc      *ld.JsonLdProcessor
	options   *ld.JsonLdOptions
	docLoader *ld.CachingDocumentLoader

	cacheMu   sync.RWMutex
	poolCache map[string]*provider.Image
}

func init() {
	wallpaper.RegisterProvider(ProviderName, func(cfg *wallpaper.Config, client *http.Client) provider.ImageProvider {
		return NewProvider(cfg, client)
	})
}

// NewProvider creates a new Getty provider.
func NewProvider(cfg *wallpaper.Config, client *http.Client) *Provider {
	if client == nil {
		client = http.DefaultClient
	}
	docLoader := ld.NewCachingDocumentLoader(ld.NewDefaultDocumentLoader(client))
	opts := ld.NewJsonLdOptions("")
	opts.DocumentLoader = docLoader

	return &Provider{
		cfg:            cfg,
		client:         client,
		apiEndpointFmt: apiEndpoint,
		proc:           ld.NewJsonLdProcessor(),
		options:        opts,
		docLoader:      docLoader,
		poolCache:      make(map[string]*provider.Image),
	}
}

func (p *Provider) ID() string      { return ProviderName }
func (p *Provider) HomeURL() string { return "https://www.getty.edu/art/collection/" }

func (p *Provider) Name() string {
	return i18n.T("The Getty")
}

func (p *Provider) Title() string { return "The Getty" }

//go:embed getty.png
var iconData []byte

func (p *Provider) GetProviderIcon() interface{} { return iconData }

func (p *Provider) Type() provider.ProviderType {
	return provider.TypeMuseum
}

func (p *Provider) GetAttributionType() provider.AttributionType {
	return provider.AttributionBy
}

func (p *Provider) SupportsUserQueries() bool { return false }

func (p *Provider) ParseURL(url string) (string, error) {
	return "", fmt.Errorf("user queries not supported for Getty")
}

// GetAPIPacing implements the PacedProvider interface.
func (p *Provider) GetAPIPacing() time.Duration {
	return 200 * time.Millisecond
}

// GetProcessPacing implements the PacedProvider interface.
func (p *Provider) GetProcessPacing() time.Duration {
	return 500 * time.Millisecond
}

// FetchImages fetches images sequentially based on the page number and curated UUIDs.
func (p *Provider) FetchImages(ctx context.Context, query string, page int) ([]provider.Image, error) {
	entry := curation.GetManager().GetEntry(p.ID(), query)
	if entry == nil || entry.Type != "curated" || len(entry.IDs) == 0 {
		return nil, nil
	}
	ids := entry.IDs

	const pageSize = 10
	start := (page - 1) * pageSize
	if start >= len(ids) {
		return nil, nil
	}
	end := start + pageSize
	if end > len(ids) {
		end = len(ids)
	}

	pageIDs := ids[start:end]
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	batchCtx, batchCancel := context.WithCancel(ctx)
	defer batchCancel()

	results := make([]*provider.Image, len(pageIDs))
	errs := make([]error, len(pageIDs))
	limiter := rate.NewLimiter(rate.Every(p.GetAPIPacing()), 1)
	sem := make(chan struct{}, 3)

	var wg sync.WaitGroup
	var consecutiveErrs atomic.Int32

	for i, uuid := range pageIDs {
		if err := limiter.Wait(batchCtx); err != nil {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-batchCtx.Done():
		}
		if batchCtx.Err() != nil {
			break
		}

		wg.Add(1)
		go func(idx int, objectUUID string) {
			defer wg.Done()
			defer func() { <-sem }()

			img, err := p.fetchObjectByUUID(batchCtx, objectUUID)
			if err != nil {
				if batchCtx.Err() == nil {
					log.Printf("Getty: Error fetching artwork %s: %v", objectUUID, err)
				}
				errs[idx] = err
				if consecutiveErrs.Add(1) >= 3 {
					batchCancel()
				}
				return
			}
			consecutiveErrs.Store(0)
			results[idx] = img
		}(i, uuid)
	}
	wg.Wait()

	var images []provider.Image
	var firstErr error
	errCount := 0
	for i := range pageIDs {
		if results[i] != nil {
			images = append(images, *results[i])
		} else if errs[i] != nil {
			errCount++
			if firstErr == nil {
				firstErr = errs[i]
			}
		}
	}

	if len(images) == 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if firstErr != nil {
			return nil, &provider.UpstreamBatchError{Count: errCount, Err: firstErr}
		}
	}
	return images, nil
}

func (p *Provider) endpointFormat() string {
	if p.apiEndpointFmt != "" {
		return p.apiEndpointFmt
	}
	return apiEndpoint
}

func (p *Provider) fetchObjectByUUID(ctx context.Context, uuid string) (*provider.Image, error) {
	p.cacheMu.RLock()
	cached, ok := p.poolCache[uuid]
	p.cacheMu.RUnlock()
	if ok && cached != nil {
		cp := *cached
		return &cp, nil
	}

	manifestURL := fmt.Sprintf(p.endpointFormat(), uuid)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bad status from API: %s", resp.Status)
	}

	var doc map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, err
	}

	img, err := p.parseGettyJSONLD(doc)
	if err != nil {
		return nil, err
	}

	img.Path, img.Width, img.Height = p.resolveIIIFMaster(ctx, img.Path)
	img.ID = uuid
	if img.ViewURL == "" {
		img.ViewURL = fmt.Sprintf("https://www.getty.edu/art/collection/object/%s", uuid)
	}
	img.Provider = ProviderName

	stored := *img
	p.cacheMu.Lock()
	p.poolCache[uuid] = &stored
	p.cacheMu.Unlock()

	return img, nil
}

func extractIIIFServiceBase(rawURL string) (string, bool) {
	idx := strings.Index(rawURL, "/full/")
	if idx <= 0 {
		return "", false
	}
	return rawURL[:idx], true
}

func confinedDimensions(w, h, maxDim int) (int, int) {
	if w <= 0 || h <= 0 || maxDim <= 0 || (w <= maxDim && h <= maxDim) {
		return w, h
	}
	if w >= h {
		scaledH := int(math.Round(float64(h) * float64(maxDim) / float64(w)))
		if scaledH < 1 {
			scaledH = 1
		}
		return maxDim, scaledH
	}
	scaledW := int(math.Round(float64(w) * float64(maxDim) / float64(h)))
	if scaledW < 1 {
		scaledW = 1
	}
	return scaledW, maxDim
}

type iiifSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func buildGettyMasterIIIF(serviceBase string, nativeW, nativeH int, sizes []iiifSize) (string, int, int) {
	if nativeW <= GettyMaxMasterIIIFDim && nativeH <= GettyMaxMasterIIIFDim {
		return fmt.Sprintf("%s/full/max/0/default.jpg", serviceBase), nativeW, nativeH
	}
	var best iiifSize
	for _, sz := range sizes {
		if sz.Width <= 0 || sz.Height <= 0 || sz.Width > GettyMaxMasterIIIFDim || sz.Height > GettyMaxMasterIIIFDim {
			continue
		}
		if sz.Width*sz.Height > best.Width*best.Height {
			best = sz
		}
	}
	if best.Width > 0 && best.Height > 0 {
		return fmt.Sprintf("%s/full/%d,%d/0/default.jpg", serviceBase, best.Width, best.Height), best.Width, best.Height
	}
	effW, effH := confinedDimensions(nativeW, nativeH, GettyMaxMasterIIIFDim)
	return fmt.Sprintf("%s/full/!%d,%d/0/default.jpg", serviceBase, GettyMaxMasterIIIFDim, GettyMaxMasterIIIFDim), effW, effH
}

func thumbnailIIIFURL(masterURL string) string {
	if base, ok := extractIIIFServiceBase(masterURL); ok {
		return base + "/full/800,/0/default.jpg"
	}
	return masterURL
}

func (p *Provider) fetchIIIFDimensions(ctx context.Context, serviceBase string) (int, int, []iiifSize, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serviceBase+"/info.json", nil)
	if err != nil {
		return 0, 0, nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, 0, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, 0, nil, fmt.Errorf("info.json status: %s", resp.Status)
	}

	var info struct {
		Width  int        `json:"width"`
		Height int        `json:"height"`
		Sizes  []iiifSize `json:"sizes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return 0, 0, nil, err
	}
	if info.Width <= 0 || info.Height <= 0 {
		return 0, 0, nil, errors.New("missing IIIF dimensions")
	}
	return info.Width, info.Height, info.Sizes, nil
}

func (p *Provider) resolveIIIFMaster(ctx context.Context, rawURL string) (string, int, int) {
	base, ok := extractIIIFServiceBase(rawURL)
	if !ok {
		return rawURL, 0, 0
	}
	w, h, sizes, err := p.fetchIIIFDimensions(ctx, base)
	if err != nil {
		return fmt.Sprintf("%s/full/max/0/default.jpg", base), 0, 0
	}
	return buildGettyMasterIIIF(base, w, h, sizes)
}

// FetchThumbnails implements provider.ThumbnailProvider.
func (p *Provider) FetchThumbnails(ctx context.Context, ids []string) ([]provider.Thumbnail, error) {
	thumbnails := make([]provider.Thumbnail, len(ids))
	var wg sync.WaitGroup
	limiter := rate.NewLimiter(rate.Every(p.GetAPIPacing()), 1)

	for i, id := range ids {
		wg.Add(1)
		go func(index int, artworkID string) {
			defer wg.Done()
			_ = limiter.Wait(ctx)
			img, err := p.fetchObjectByUUID(ctx, artworkID)
			if err != nil {
				log.Printf("Getty: Failed to fetch %s for thumbnails: %v", artworkID, err)
				return
			}
			if img != nil && img.Path != "" {
				// Prefer a smaller image for gallery preview; fall back to master if resize fails.
				thumbURL := thumbnailIIIFURL(img.Path)
				thumbnails[index] = provider.Thumbnail{
					ID:          artworkID,
					URL:         thumbURL,
					FallbackURL: img.Path,
					ViewURL:     img.ViewURL,
					Title:       img.Title,
					Artist:      img.Artist,
					Year:        img.Year,
				}
			}
		}(i, id)
	}
	wg.Wait()

	var validThumbnails []provider.Thumbnail
	for _, t := range thumbnails {
		if t.URL != "" {
			validThumbnails = append(validThumbnails, t)
		}
	}
	return validThumbnails, nil
}

func (p *Provider) parseGettyJSONLD(doc map[string]interface{}) (*provider.Image, error) {
	// Create a frame to extract exactly what we need
	frame := map[string]interface{}{
		"@context": "https://linked.art/ns/v1/linked-art.json",
		"@type":    "HumanMadeObject",
	}

	framed, err := p.proc.Frame(doc, frame, p.options)
	if err != nil {
		return nil, err
	}

	// Safely extract from framed graph
	graph, ok := framed["@graph"].([]interface{})
	if !ok || len(graph) == 0 {
		return nil, errors.New("no graph in framed json-ld")
	}

	obj, ok := graph[0].(map[string]interface{})
	if !ok {
		return nil, errors.New("invalid graph object")
	}

	title := "Unknown Title"
	if label, ok := obj["_label"].(string); ok {
		title = label
	}

	author := "Unknown Artist"
	if prodBy, ok := obj["produced_by"].(map[string]interface{}); ok {
		if carried, ok := prodBy["carried_out_by"].([]interface{}); ok && len(carried) > 0 {
			if artist, ok := carried[0].(map[string]interface{}); ok {
				if name, ok := artist["_label"].(string); ok {
					author = name
				}
			}
		}
	}

	imageURL := extractGettyRepresentationURL(obj)
	// Fallback: JSON-LD framing can drop the representation field for some objects.
	// In that case, extract the IIIF URL directly from the raw (unframed) document.
	if imageURL == "" {
		imageURL = extractGettyRepresentationURL(doc)
	}
	if imageURL == "" {
		return nil, errors.New("no image representation found")
	}

	viewURL := ""
	if subjectOf, ok := obj["subject_of"].([]interface{}); ok {
		for _, so := range subjectOf {
			if soMap, ok := so.(map[string]interface{}); ok {
				if format, ok := soMap["format"].(string); ok && format == "text/html" {
					if id, ok := soMap["id"].(string); ok {
						viewURL = id
						break
					}
				}
			}
		}
	}

	year := ""
	if prodBy, ok := obj["produced_by"].(map[string]interface{}); ok {
		if timespan, ok := prodBy["timespan"].(map[string]interface{}); ok {
			if l, ok := timespan["_label"].(string); ok {
				year = l
			}
		}
	}

	img := &provider.Image{
		Path:        imageURL,
		Attribution: fmt.Sprintf("%s - %s", author, title),
		Title:       title,
		Artist:      author,
		Year:        year,
		ViewURL:     viewURL,
	}

	return img, nil
}

func extractGettyRepresentationURL(source map[string]interface{}) string {
	if rep, ok := source["representation"].([]interface{}); ok && len(rep) > 0 {
		if rObj, ok := rep[0].(map[string]interface{}); ok {
			if id, ok := rObj["id"].(string); ok && id != "" {
				return strings.ReplaceAll(id, "/full/full/0/default.jpg", "/full/max/0/default.jpg")
			}
		}
	}
	return ""
}

// EnrichImage is a no-op
func (p *Provider) EnrichImage(_ context.Context, img provider.Image) (provider.Image, error) {
	return img, nil
}

// --- UI Implementation ---

func (p *Provider) CreateSettingsPanel(sm setting.SettingsManager) *schema.PanelSchema {
	return schema.CreateMuseumSettingsPanel(schema.MuseumSettingsConfig{
		MuseumFramingGetFunc: func() bool { return p.cfg.GetMuseumFraming(p.ID()) },
		MuseumFramingSetFunc: func(val bool) { p.cfg.SetMuseumFraming(p.ID(), val) },
		ID:                   "Getty",
		Title:                i18n.T("The J. Paul Getty Museum"),
		Location:             i18n.T("Los Angeles, CA, USA"),
		LicenseURL:           "https://www.getty.edu/about/open-content-program/",
		Description:          i18n.T("The J. Paul Getty Museum features European paintings, drawings, sculpture, illuminated manuscripts, decorative arts, and photography from its beginnings to the present, gathered internationally."),
		MapQuery:             "J. Paul Getty Museum Los Angeles",
		WebsiteURL:           "https://www.getty.edu/visit/",
		DonateURL:            "https://www.getty.edu/about/join-and-give/",
	}, sm.OpenURL)
}

func (p *Provider) CreateQueryPanel(sm setting.SettingsManager, _ string) *schema.PanelSchema {
	return wallpaper.CreateCuratedQueryPanel(p, sm, p.cfg)
}
