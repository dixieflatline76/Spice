package cleveland

import (
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

func TestObjectURLRegex(t *testing.T) {
	tests := []struct {
		url    string
		match  bool
		accNum string
	}{
		{"https://www.clevelandart.org/art/1958.31", true, "1958.31"},
		{"https://www.clevelandart.org/art/1927.1984", true, "1927.1984"},
		{"https://www.clevelandart.org/art/2015.123.4", true, "2015.123.4"},
		{"https://www.metmuseum.org/art/collection/search/12345", false, ""},
		{"https://example.com", false, ""},
	}

	for _, tt := range tests {
		matches := ObjectURLRegex.FindStringSubmatch(tt.url)
		if tt.match {
			if len(matches) < 2 {
				t.Errorf("expected match for %q, got none", tt.url)
			} else if matches[1] != tt.accNum {
				t.Errorf("expected %q for %q, got %q", tt.accNum, tt.url, matches[1])
			}
		} else {
			if len(matches) > 0 {
				t.Errorf("expected no match for %q, got %v", tt.url, matches)
			}
		}
	}
}

func TestArtworkToImage_Landscape(t *testing.T) {
	p := &Provider{
		poolCache: make(map[int]*provider.Image),
	}

	art := apiArtwork{
		ID:              141639,
		AccessionNumber: "1965.233",
		Title:           "Twilight in the Wilderness",
		URL:             "https://www.clevelandart.org/art/1965.233",
		Images: &apiImages{
			Print: &apiImageSize{
				URL:    "https://openaccess-cdn.clevelandart.org/1965.233/1965.233_print.jpg",
				Width:  "3400",
				Height: "2123",
			},
		},
		Creators: []apiCreator{
			{Description: "Frederic Edwin Church (American, 1826-1900)", Role: "artist"},
		},
	}

	img := p.artworkToImage(&art)
	if img == nil {
		t.Fatal("expected image for landscape artwork")
	}
	if img.Path != "https://openaccess-cdn.clevelandart.org/1965.233/1965.233_print.jpg" {
		t.Errorf("unexpected image path: %s", img.Path)
	}
	if img.Attribution != "Frederic Edwin Church (American, 1826-1900) - Twilight in the Wilderness" {
		t.Errorf("unexpected attribution: %s", img.Attribution)
	}
}

func TestArtworkToImage_NoImages(t *testing.T) {
	p := &Provider{
		poolCache: make(map[int]*provider.Image),
	}

	art := apiArtwork{
		ID:    12345,
		Title: "No Image",
	}

	img := p.artworkToImage(&art)
	if img != nil {
		t.Error("expected nil for artwork with no images")
	}
}

func TestArtworkToImage_CuratorialDescriptionAndFallbacks(t *testing.T) {
	p := &Provider{
		poolCache: make(map[int]*provider.Image),
	}

	// 1. Technique + WallDescription (HTML stripped)
	artWall := apiArtwork{
		ID:              1,
		AccessionNumber: "1958.31",
		Title:           "Cupid and Psyche",
		CreationDate:    "1817",
		Technique:       "Oil on canvas",
		WallDescription: "<p>Painted in <i>Brussels</i> during exile.</p>",
		DidYouKnow:      "Fallback fact",
		Images: &apiImages{
			Web: &apiImageSize{URL: "https://example.com/web.jpg", Width: "2000", Height: "1500"},
		},
	}
	img1 := p.artworkToImage(&artWall)
	if img1 == nil {
		t.Fatal("expected image from Web fallback")
	}
	if img1.ViewURL != "https://www.clevelandart.org/art/1958.31" {
		t.Errorf("unexpected fallback ViewURL: %q", img1.ViewURL)
	}
	if img1.Description != "Oil on canvas. Painted in Brussels during exile." {
		t.Errorf("unexpected Description: %q", img1.Description)
	}
	if img1.Year != "1817" {
		t.Errorf("unexpected Year: %q", img1.Year)
	}

	// 2. Fallback to DidYouKnow when WallDescription is empty (no Technique)
	artFun := apiArtwork{
		ID:         2,
		Title:      "Starry Study",
		DidYouKnow: "<p>Painted at <b>night</b>.</p>",
		Images: &apiImages{
			Print: &apiImageSize{URL: "https://example.com/print.jpg", Width: "3000", Height: "2000"},
		},
	}
	img2 := p.artworkToImage(&artFun)
	if img2 == nil || img2.Description != "Painted at night." {
		t.Errorf("expected DidYouKnow fallback description, got %+v", img2)
	}

	// 3. Technique only when both WallDescription and DidYouKnow are empty
	artTech := apiArtwork{
		ID:        3,
		Title:     "Bronze Vessel",
		Technique: "Cast bronze",
		Images: &apiImages{
			Print: &apiImageSize{URL: "https://example.com/bronze.jpg", Width: "3000", Height: "2000"},
		},
	}
	img3 := p.artworkToImage(&artTech)
	if img3 == nil || img3.Description != "Cast bronze" {
		t.Errorf("expected Technique-only description, got %+v", img3)
	}

	// 4. Empty image URL returns nil
	artEmptyURL := apiArtwork{
		ID:     4,
		Images: &apiImages{Print: &apiImageSize{URL: ""}},
	}
	if p.artworkToImage(&artEmptyURL) != nil {
		t.Error("expected nil for empty image URL")
	}
}
