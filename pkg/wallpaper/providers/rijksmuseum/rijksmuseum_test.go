package rijksmuseum

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/curation"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

func TestExtractTitle(t *testing.T) {
	raw := json.RawMessage(`[
		{"type": "Name", "content": "De Nachtwacht", "language": [{"id": "http://vocab.getty.edu/aat/300388256", "type": "Language"}]},
		{"type": "Name", "content": "The Night Watch", "classified_as": [{"id": "http://vocab.getty.edu/aat/300404670", "type": "Type"}], "language": [{"id": "http://vocab.getty.edu/aat/300388277", "type": "Language"}]},
		{"type": "Identifier", "content": "SK-C-5", "classified_as": [{"id": "http://vocab.getty.edu/aat/300312355", "type": "Type"}]}
	]`)

	title := ExtractTitle(raw)
	if title != "The Night Watch" {
		t.Errorf("expected 'The Night Watch', got %q", title)
	}
}

func TestExtractTitle_FallbackToAnyEnglish(t *testing.T) {
	raw := json.RawMessage(`[
		{"type": "Name", "content": "Some English Title", "language": [{"id": "http://vocab.getty.edu/aat/300388277", "type": "Language"}]}
	]`)

	title := ExtractTitle(raw)
	if title != "Some English Title" {
		t.Errorf("expected 'Some English Title', got %q", title)
	}
}

func TestExtractTitle_FallbackToAnyName(t *testing.T) {
	raw := json.RawMessage(`[
		{"type": "Name", "content": "Een Nederlandse Titel", "language": [{"id": "http://vocab.getty.edu/aat/300388256", "type": "Language"}]}
	]`)

	title := ExtractTitle(raw)
	if title != "Een Nederlandse Titel" {
		t.Errorf("expected 'Een Nederlandse Titel', got %q", title)
	}
}

func TestExtractObjectNumber(t *testing.T) {
	raw := json.RawMessage(`[
		{"type": "Name", "content": "The Night Watch", "language": []},
		{"type": "Identifier", "content": "SK-C-5", "classified_as": [{"id": "http://vocab.getty.edu/aat/300312355", "type": "Type"}]}
	]`)

	objNum := ExtractObjectNumber(raw)
	if objNum != "SK-C-5" {
		t.Errorf("expected 'SK-C-5', got %q", objNum)
	}
}

func TestExtractArtist(t *testing.T) {
	p := &Production{
		ReferredToBy: []LinguisticObject{
			{Content: "Rembrandt van Rijn", ClassifiedAs: []ClassifiedAsItem{{ID: aatArtistStatement}}, Language: []TypedRef{{ID: aatEnglish}}},
		},
	}

	artist := ExtractArtist(p)
	if artist != "Rembrandt van Rijn" {
		t.Errorf("expected 'Rembrandt van Rijn', got %q", artist)
	}
}

func TestExtractArtist_Nil(t *testing.T) {
	artist := ExtractArtist(nil)
	if artist != "" {
		t.Errorf("expected empty string, got %q", artist)
	}
}

func TestExtractDimensions(t *testing.T) {
	raw := json.RawMessage(`[
		{"type": "LinguisticObject", "content": "height 379.5 cm × width 453.5 cm", "classified_as": [{"id": "http://vocab.getty.edu/aat/300435430", "type": "Type"}], "language": [{"id": "http://vocab.getty.edu/aat/300388277", "type": "Language"}]}
	]`)

	width, height := ExtractDimensions(raw)
	if width != 453.5 || height != 379.5 {
		t.Errorf("expected 453.5x379.5, got %.1fx%.1f", width, height)
	}
}

func TestExtractDimensions_LowercaseX(t *testing.T) {
	raw := json.RawMessage(`[
		{"type": "LinguisticObject", "content": "height 11 cm x width 9.5 cm", "classified_as": [{"id": "http://vocab.getty.edu/aat/300435430", "type": "Type"}], "language": [{"id": "http://vocab.getty.edu/aat/300388277", "type": "Language"}]}
	]`)

	width, height := ExtractDimensions(raw)
	if width != 9.5 || height != 11 {
		t.Errorf("expected 9.5x11, got %.1fx%.1f", width, height)
	}
}

func TestBuildObjectURL(t *testing.T) {
	url := BuildObjectURL("SK-C-5")
	expected := "https://www.rijksmuseum.nl/en/collection/SK-C-5"
	if url != expected {
		t.Errorf("expected %q, got %q", expected, url)
	}
}

func TestBuildObjectURL_Empty(t *testing.T) {
	url := BuildObjectURL("")
	if url != WebBaseURL {
		t.Errorf("expected %q, got %q", WebBaseURL, url)
	}
}

func TestObjectURLRegex(t *testing.T) {
	tests := []struct {
		url    string
		match  bool
		number string
	}{
		{"https://www.rijksmuseum.nl/en/collection/SK-C-5", true, "SK-C-5"},
		{"https://www.rijksmuseum.nl/nl/collection/SK-A-2344", true, "SK-A-2344"},
		{"https://www.rijksmuseum.nl/en/collection/RP-P-1878-A-1234", true, "RP-P-1878-A-1234"},
		{"https://www.metmuseum.org/art/collection/search/437261", false, ""},
		{"https://example.com", false, ""},
	}

	for _, tt := range tests {
		matches := ObjectURLRegex.FindStringSubmatch(tt.url)
		if tt.match {
			if len(matches) < 2 {
				t.Errorf("expected match for %q, got none", tt.url)
			} else if matches[1] != tt.number {
				t.Errorf("expected %q for %q, got %q", tt.number, tt.url, matches[1])
			}
		} else {
			if len(matches) > 0 {
				t.Errorf("expected no match for %q, got %v", tt.url, matches)
			}
		}
	}
}

type rijksRoundTripFunc func(*http.Request) (*http.Response, error)

func (f rijksRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchCuratedAndResolveObject_PopulatesTitleArtistYear(t *testing.T) {
	p := &Provider{
		poolCache: make(map[string]*provider.Image),
	}

	// 1. fetchCurated populates Title, Artist, Year, and skips empty ImageURL
	entry := &curation.CollectionEntry{
		Type: "curated",
		Items: []curation.PreResolvedItem{
			{ID: "skip-empty", Title: "Missing URL", ImageURL: ""},
			{
				ID:          "200107928",
				AccessionID: "SK-C-5",
				Title:       "The Night Watch",
				Artist:      "Rembrandt van Rijn",
				Year:        "1642",
				ImageURL:    "https://iiif.micr.io/test/full/max/0/default.jpg",
			},
		},
	}
	imgs, err := p.fetchCurated(entry, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(imgs) != 1 {
		t.Fatalf("expected 1 image, got %d", len(imgs))
	}
	if imgs[0].Title != "The Night Watch" || imgs[0].Artist != "Rembrandt van Rijn" || imgs[0].Year != "1642" {
		t.Errorf("expected Title/Artist/Year populated, got %+v", imgs[0])
	}
	if imgs[0].Attribution != "Rembrandt van Rijn - The Night Watch" {
		t.Errorf("unexpected Attribution: %q", imgs[0].Attribution)
	}
	// Empty items and out-of-range page return nil, nil
	if emptyImgs, err := p.fetchCurated(&curation.CollectionEntry{}, 1); err != nil || emptyImgs != nil {
		t.Errorf("expected nil, nil for empty curated entry")
	}
	if outImgs, err := p.fetchCurated(entry, 99); err != nil || outImgs != nil {
		t.Errorf("expected nil, nil for out-of-range page")
	}

	// 2. resolveObjectToImage populates Title and Artist (and covers cache hit + missing links)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/ld+json")
		switch r.URL.Path {
		case "/200107928":
			_, _ = w.Write([]byte(`{
				"identified_by": [
					{"type": "Name", "content": "The Milkmaid", "language": [{"id": "http://vocab.getty.edu/aat/300388277"}]},
					{"type": "Identifier", "content": "SK-A-2344", "classified_as": [{"id": "http://vocab.getty.edu/aat/300312355"}]}
				],
				"produced_by": {
					"referred_to_by": [{"content": "Johannes Vermeer", "classified_as": [{"id": "http://vocab.getty.edu/aat/300435416"}], "language": [{"id": "http://vocab.getty.edu/aat/300388277"}]}]
				},
				"shows": [{"id": "https://id.rijksmuseum.nl/vi-1"}]
			}`))
		case "/vi-1":
			_, _ = w.Write([]byte(`{"digitally_shown_by": [{"id": "https://id.rijksmuseum.nl/dig-1"}]}`))
		case "/dig-1":
			_, _ = w.Write([]byte(`{"access_point": [{"id": "https://iiif.micr.io/milkmaid/full/max/0/default.jpg"}]}`))
		case "/no-shows":
			_, _ = w.Write([]byte(`{"identified_by": [{"type": "Name", "content": "No Visual"}]}`))
		case "/no-dig":
			_, _ = w.Write([]byte(`{"shows": [{"id": "https://id.rijksmuseum.nl/vi-empty"}]}`))
		case "/vi-empty":
			_, _ = w.Write([]byte(`{"digitally_shown_by": []}`))
		case "/no-access":
			_, _ = w.Write([]byte(`{"shows": [{"id": "https://id.rijksmuseum.nl/vi-no-acc"}]}`))
		case "/vi-no-acc":
			_, _ = w.Write([]byte(`{"digitally_shown_by": [{"id": "https://id.rijksmuseum.nl/dig-empty"}]}`))
		case "/dig-empty":
			_, _ = w.Write([]byte(`{"access_point": [{"id": ""}]}`))
		case "/vi-err":
			_, _ = w.Write([]byte(`{"shows": [{"id": "https://id.rijksmuseum.nl/status-500"}]}`))
		case "/dig-err":
			_, _ = w.Write([]byte(`{"shows": [{"id": "https://id.rijksmuseum.nl/vi-dig-err"}]}`))
		case "/vi-dig-err":
			_, _ = w.Write([]byte(`{"digitally_shown_by": [{"id": "https://id.rijksmuseum.nl/status-500"}]}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer ts.Close()

	p.client = &http.Client{
		Transport: rijksRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			u, _ := req.URL.Parse(ts.URL + req.URL.RequestURI())
			req.URL = u
			return http.DefaultTransport.RoundTrip(req)
		}),
	}

	resolved, err := p.resolveObjectToImage(context.Background(), "200107928")
	if err != nil || resolved == nil {
		t.Fatalf("expected resolved image, got err=%v", err)
	}
	if resolved.Title != "The Milkmaid" || resolved.Artist != "Johannes Vermeer" {
		t.Errorf("expected Title/Artist populated, got %+v", resolved)
	}
	// Cache hit
	cached, err := p.resolveObjectToImage(context.Background(), "200107928")
	if err != nil || cached != resolved {
		t.Errorf("expected cached pointer on repeat resolve")
	}
	// Missing links & upstream errors
	for _, id := range []string{"no-shows", "no-dig", "no-access"} {
		res, err := p.resolveObjectToImage(context.Background(), id)
		if err != nil || res != nil {
			t.Errorf("expected nil, nil for %s, got %+v, %v", id, res, err)
		}
	}
	for _, id := range []string{"status-500", "vi-err", "dig-err"} {
		if _, err := p.resolveObjectToImage(context.Background(), id); err == nil {
			t.Errorf("expected error for %s", id)
		}
	}
}
