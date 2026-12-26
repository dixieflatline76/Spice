package smk

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/curation"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

//go:embed smk.png
var iconData []byte

const (
	// ProviderName is the unique identifier used for plugin registration
	ProviderName         = "StatensMuseumForKunst"
	ProviderTitle        = "SMK"
	APIBaseURL           = "https://api.smk.dk/api/v1/art"
	CollectionHighlights = "smk_highlights"
)

// ObjectURLRegex matches direct open.smk.dk artwork URLs (e.g. https://open.smk.dk/en/artwork/image/KMS1).
var ObjectURLRegex = regexp.MustCompile(`(?i)^https?://(?:open\.)?smk\.dk/(?:[a-z]{2}/)?artwork/image/([^/?#]+)`)

type Config interface {
	GetImgShuffle() bool
	AddStatensMuseumForKunstQuery(desc, url string, active bool) (string, error)
	GetStatensMuseumForKunstQueries() []wallpaper.ImageQuery
	EnableStatensMuseumForKunstQuery(id string) error
	DisableStatensMuseumForKunstQuery(id string) error
	EnableImageQuery(id string) error
	DisableImageQuery(id string) error
	RemoveImageQuery(id string) error
	GetMuseumFraming(providerID string) bool
	SetMuseumFraming(providerID string, enabled bool)
}

type Provider struct {
	cfg        *wallpaper.Config
	httpClient *http.Client
}

func init() {
	wallpaper.RegisterProvider(ProviderName, func(cfg *wallpaper.Config, client *http.Client) provider.ImageProvider {
		return NewProvider(cfg, client)
	})
}

func NewProvider(cfg *wallpaper.Config, httpClient *http.Client) *Provider {
	return &Provider{
		cfg:        cfg,
		httpClient: httpClient,
	}
}

func (p *Provider) ID() string {
	return "StatensMuseumForKunst"
}

func (p *Provider) Name() string {
	return i18n.T("Statens Museum for Kunst")
}

func (p *Provider) Title() string {
	return ProviderTitle
}

func (p *Provider) GetProviderIcon() interface{} {
	return iconData
}

func (p *Provider) GetClient() *http.Client {
	return p.httpClient
}

func (p *Provider) Type() provider.ProviderType {
	return provider.TypeMuseum
}

func (p *Provider) GetAttributionType() provider.AttributionType {
	return provider.AttributionBy
}

func (p *Provider) HomeURL() string {
	return "https://www.smk.dk/en/"
}

func (p *Provider) SupportsUserQueries() bool {
	return false
}

// GetAPIPacing implements provider.PacedProvider so Dispatcher spaces SMK metadata calls.
func (p *Provider) GetAPIPacing() time.Duration {
	return 300 * time.Millisecond
}

// GetProcessPacing implements provider.PacedProvider so Dispatcher spaces SMK IIIF image downloads.
func (p *Provider) GetProcessPacing() time.Duration {
	return 750 * time.Millisecond
}

func (p *Provider) ParseURL(webURL string) (string, error) {
	trimmed := strings.TrimSpace(webURL)
	if matches := ObjectURLRegex.FindStringSubmatch(trimmed); len(matches) > 1 {
		return "object:" + matches[1], nil
	}
	return "", fmt.Errorf("user queries not supported for SMK")
}

func (p *Provider) FetchImages(ctx context.Context, apiURL string, page int) ([]provider.Image, error) {
	if strings.HasPrefix(apiURL, "object:") {
		if page > 1 {
			return nil, nil
		}
		id := strings.TrimSpace(strings.TrimPrefix(apiURL, "object:"))
		if id == "" {
			return nil, nil
		}
		img, err := p.fetchArtworkDetails(ctx, id)
		if err != nil {
			return nil, err
		}
		if img == nil {
			return nil, nil
		}
		return []provider.Image{*img}, nil
	}

	if strings.HasPrefix(apiURL, "search:") {
		return p.fetchDynamicSearch(ctx, strings.TrimPrefix(apiURL, "search:"), page)
	}

	ids, err := p.resolveQueryToIDs(apiURL)
	if err != nil {
		return nil, err
	}

	const pageSize = 15
	start := (page - 1) * pageSize
	if start >= len(ids) {
		return nil, nil // No more images
	}

	end := start + pageSize
	if end > len(ids) {
		end = len(ids)
	}

	batch := ids[start:end]

	var images []provider.Image
	var firstErr error
	consecutiveErrs := 0

	for _, id := range batch {
		if ctx.Err() != nil {
			if len(images) == 0 {
				return nil, ctx.Err()
			}
			break
		}
		img, err := p.fetchArtworkDetails(ctx, id)
		if err != nil {
			log.Printf("SMK: Error fetching artwork %s: %v", id, err)
			if firstErr == nil {
				firstErr = err
			}
			consecutiveErrs++
			if consecutiveErrs >= 3 {
				break
			}
			continue
		}
		consecutiveErrs = 0
		if img != nil {
			images = append(images, *img)
		}
	}

	if len(images) == 0 && firstErr != nil {
		return nil, &provider.UpstreamBatchError{Count: consecutiveErrs, Err: firstErr}
	}

	return images, nil
}

func (p *Provider) resolveQueryToIDs(query string) ([]string, error) {
	entry := curation.GetManager().GetEntry(p.ID(), query)
	if entry == nil {
		entry = curation.GetManager().GetEntry(p.ID(), CollectionHighlights)
	}
	if entry != nil && entry.Type == "curated" {
		ids := make([]string, len(entry.IDs))
		copy(ids, entry.IDs)
		return ids, nil
	}
	return nil, fmt.Errorf("query not found and fallback unavailable: %s", query)
}

type smkAPIItem struct {
	ObjectNumber string `json:"object_number"`
	Titles       []struct {
		Title    string `json:"title"`
		Language string `json:"language"`
	} `json:"titles"`
	Artist         []string `json:"artist"`
	ProductionDate []struct {
		Period string `json:"period"`
	} `json:"production_date"`
	Techniques     []string `json:"techniques"`
	ImageThumbnail string   `json:"image_thumbnail"`
	ImageNative    string   `json:"image_native"`
	ImageIIIFID    string   `json:"image_iiif_id"`
	ImageWidth     int      `json:"image_width"`
	ImageHeight    int      `json:"image_height"`
	FrontendURL    string   `json:"frontend_url"`
	Colors         []string `json:"colors"`
}

func (p *Provider) smkItemToImage(fallbackID string, item smkAPIItem) *provider.Image {
	id := strings.TrimSpace(item.ObjectNumber)
	if id == "" {
		id = fallbackID
	}
	if id == "" {
		return nil
	}

	// Policy-free URL resolution: prefer direct unscaled IIIF master URL when SMK provides an IIIF ID
	// (avoiding SMK's slow /api/v1/download/ export proxy), falling back unconditionally to ImageNative
	// or ImageThumbnail without resolution or URL-substring filtering.
	imgURL := ""
	if item.ImageIIIFID != "" {
		imgURL = fmt.Sprintf("%s/full/max/0/default.jpg", strings.TrimRight(item.ImageIIIFID, "/"))
	} else if item.ImageNative != "" {
		imgURL = item.ImageNative
	} else if item.ImageThumbnail != "" {
		imgURL = item.ImageThumbnail
	}
	if imgURL == "" {
		return nil
	}

	title := "Unknown"
	imgTitle := ""
	if len(item.Titles) > 0 {
		title = item.Titles[0].Title
		for _, t := range item.Titles {
			if t.Language == "en" || t.Language == "engelsk" {
				title = t.Title
			}
		}
		imgTitle = provider.CleanMetadataText(title, 200)
	}

	artist := "Unknown"
	imgArtist := ""
	if len(item.Artist) > 0 {
		artist = item.Artist[0]
		imgArtist = strings.TrimSpace(item.Artist[0])
	}

	year := ""
	for _, pd := range item.ProductionDate {
		if cleaned := provider.CleanMetadataText(pd.Period, 80); cleaned != "" {
			year = cleaned
			break
		}
	}
	desc := provider.CleanMetadataText(strings.Join(item.Techniques, ", "), 300)
	attribution := fmt.Sprintf("%s, %s", title, artist)

	viewURL := item.FrontendURL
	if viewURL == "" {
		viewURL = fmt.Sprintf("https://open.smk.dk/artwork/image/%s", id)
	}

	return &provider.Image{
		ID:          id,
		Path:        imgURL,
		ViewURL:     viewURL,
		Attribution: attribution,
		Title:       imgTitle,
		Artist:      imgArtist,
		Year:        year,
		Description: desc,
		Provider:    p.ID(),
		FileType:    "image/jpeg",
		Width:       item.ImageWidth,
		Height:      item.ImageHeight,
	}
}

func (p *Provider) fetchDynamicSearch(ctx context.Context, rawTerm string, page int) ([]provider.Image, error) {
	term := strings.TrimSpace(rawTerm)
	if term == "" {
		return nil, nil
	}
	if page < 1 {
		page = 1
	}
	const pageSize = 20
	offset := (page - 1) * pageSize
	searchURL := fmt.Sprintf("%s/search/?keys=%s&filters=%%5Bhas_image%%3Atrue%%5D,%%5Bpublic_domain%%3Atrue%%5D&offset=%d&rows=%d",
		APIBaseURL, url.QueryEscape(term), offset, pageSize)

	req, err := http.NewRequestWithContext(ctx, "GET", searchURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	var result struct {
		Items []smkAPIItem `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if len(result.Items) == 0 {
		return nil, nil
	}

	images := make([]provider.Image, 0, len(result.Items))
	for _, item := range result.Items {
		if img := p.smkItemToImage("", item); img != nil {
			images = append(images, *img)
		}
	}
	return images, nil
}

func (p *Provider) fetchArtworkDetails(ctx context.Context, id string) (*provider.Image, error) {
	apiURL := fmt.Sprintf("%s/?object_number=%s", APIBaseURL, url.QueryEscape(id))
	req, err := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	var result struct {
		Items []smkAPIItem `json:"items"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	if len(result.Items) == 0 {
		return nil, fmt.Errorf("no item found for id %s", id)
	}

	return p.smkItemToImage(id, result.Items[0]), nil
}

func scaleIIIFThumbnail(apiURL string, width, height int) string {
	if strings.Contains(apiURL, "/iiif/") && strings.Contains(apiURL, "/full/!") {
		parts := strings.Split(apiURL, "/full/!")
		if len(parts) == 2 {
			subParts := strings.Split(parts[1], "/0/default.jpg")
			if len(subParts) == 2 {
				return fmt.Sprintf("%s/full/!%d,%d/0/default.jpg", parts[0], width, height)
			}
		}
	}
	return apiURL
}

// FetchThumbnails implements provider.ThumbnailProvider.
// It fetches the IIIF thumbnail URLs directly rather than the unreliable download API.
func (p *Provider) FetchThumbnails(ctx context.Context, ids []string) ([]provider.Thumbnail, error) {
	var thumbnails []provider.Thumbnail
	for _, id := range ids {
		url := fmt.Sprintf("%s/?object_number=%s", APIBaseURL, id)
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			log.Printf("SMK: Failed to create request for %s: %v", id, err)
			continue
		}

		resp, err := p.httpClient.Do(req)
		if err != nil {
			log.Printf("SMK: Failed to fetch %s for thumbnails: %v", id, err)
			continue
		}

		var result struct {
			Items []struct {
				ImageThumbnail string `json:"image_thumbnail"`
				FrontendURL    string `json:"frontend_url"`
				Titles         []struct {
					Title    string `json:"title"`
					Language string `json:"language"`
				} `json:"titles"`
				Artist []string `json:"artist"`
			} `json:"items"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			resp.Body.Close()
			log.Printf("SMK: Failed to decode %s: %v", id, err)
			continue
		}
		resp.Body.Close()

		if len(result.Items) == 0 {
			continue
		}

		item := result.Items[0]
		thumbURL := item.ImageThumbnail
		if thumbURL == "" {
			continue
		}

		// Use IIIF thumbnail URL with 800px max dimension for fast, reliable loading
		thumbURL = scaleIIIFThumbnail(thumbURL, 800, 800)

		viewURL := item.FrontendURL
		if viewURL == "" {
			viewURL = fmt.Sprintf("https://open.smk.dk/artwork/image/%s", id)
		}

		title := "Unknown"
		if len(item.Titles) > 0 {
			title = item.Titles[0].Title
			for _, t := range item.Titles {
				if t.Language == "en" || t.Language == "engelsk" {
					title = t.Title
				}
			}
		}

		artist := "Unknown"
		if len(item.Artist) > 0 {
			artist = item.Artist[0]
		}

		thumbnails = append(thumbnails, provider.Thumbnail{
			ID:      id,
			URL:     thumbURL,
			ViewURL: viewURL,
			Title:   title,
			Artist:  artist,
		})
	}
	return thumbnails, nil
}

// EnrichImage is a no-op
func (p *Provider) EnrichImage(_ context.Context, img provider.Image) (provider.Image, error) {
	return img, nil
}

func (p *Provider) GetDownloadHeaders() map[string]string {
	return map[string]string{
		"User-Agent":      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		"Accept":          "image/avif,image/webp,image/apng,image/svg+xml,image/*,*/*;q=0.8",
		"Accept-Language": "en-US,en;q=0.9",
	}
}

// --- UI Implementation (Pure Go) ---

// CreateSettingsPanel returns the declarative UI for SMK settings.
func (p *Provider) CreateSettingsPanel(sm setting.SettingsManager) *schema.PanelSchema {
	return schema.CreateMuseumSettingsPanel(schema.MuseumSettingsConfig{
		MuseumFramingGetFunc: func() bool { return p.cfg.GetMuseumFraming(p.ID()) },
		MuseumFramingSetFunc: func(val bool) { p.cfg.SetMuseumFraming(p.ID(), val) },
		ID:                   "StatensMuseumForKunst",
		Title:                ProviderTitle,
		Location:             i18n.T("Copenhagen, Denmark"),
		LicenseURL:           "https://www.smk.dk/en/article/smk-open/",
		Description:          i18n.T("Denmark's largest art museum, featuring outstanding collections of Danish and international art from the past seven centuries."),
		MapQuery:             "Statens Museum for Kunst",
		WebsiteURL:           "https://www.smk.dk/en/",
		DonateURL:            "https://www.smk.dk/en/article/donations/",
	}, sm.OpenURL)
}

func (p *Provider) CreateQueryPanel(sm setting.SettingsManager, _ string) *schema.PanelSchema {
	return wallpaper.CreateCuratedQueryPanel(p, sm, p.cfg)
}
