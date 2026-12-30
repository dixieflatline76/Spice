package i18n

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestTranslationsLoaded(t *testing.T) {
	langs := []string{"en", "de", "fr", "es", "it", "pt", "zh"}

	for _, lang := range langs {
		SetLanguage(lang)
		// Check a known key that should exist in all
		translated := T("Preferences")
		if translated == "" || translated == "Preferences" && lang != "en" {
			t.Errorf("Expected translation for 'Preferences' in %s, got: %s", lang, translated)
		}
	}
}

func TestSetLanguage(t *testing.T) {
	SetLanguage("Deutsch")
	if currentLanguage != "de" {
		t.Errorf("Expected currentLanguage to be 'de', got %s", currentLanguage)
	}

	SetLanguage("Français")
	if currentLanguage != "fr" || EffectiveLanguage() != "fr" {
		t.Errorf("Expected currentLanguage/EffectiveLanguage to be 'fr', got %s / %s", currentLanguage, EffectiveLanguage())
	}

	SetLanguage("简体中文")
	if currentLanguage != "zh" {
		t.Errorf("Expected currentLanguage to be 'zh', got %s", currentLanguage)
	}

	SetLanguage("System Default")
	if currentLanguage != "" {
		t.Errorf("Expected currentLanguage to be empty for System Default, got %s", currentLanguage)
	}
}

func TestGetTranslationsForKeys(t *testing.T) {
	keys := []string{"Preferences", "Active"}
	res := GetTranslationsForKeys(keys)

	if len(res) == 0 {
		t.Fatal("Expected translations map to be populated")
	}

	if dePrefs, ok := res["de"]["Preferences"]; !ok || dePrefs == "" {
		t.Errorf("Expected 'de' translation for 'Preferences', got %v", dePrefs)
	}

	if frLang, ok := res["fr"]["Active"]; !ok || frLang == "" {
		t.Errorf("Expected 'fr' translation for 'Active', got %v", frLang)
	}
}

func TestTf(t *testing.T) {
	SetLanguage("en")
	msg := Tf("Are you sure you want to delete {{.Description}}?", map[string]any{"Description": "test"})
	if msg != "Are you sure you want to delete test?" {
		t.Errorf("Unexpected Tf output: %s", msg)
	}
}

func TestMapLocaleToCode(t *testing.T) {
	tests := []struct {
		locale   string
		expected string
	}{
		{"en-US", "en"},
		{"de_DE", "de"},
		{"zh-TW", "zh-Hant"},
		{"zh_HK", "zh-Hant"},
		{"zh_CN", "zh"},
		{"fr-FR", "fr"},
		{"unknown-locale", "en"},
	}

	for _, tt := range tests {
		got := mapLocaleToCode(tt.locale)
		if got != tt.expected {
			t.Errorf("mapLocaleToCode(%q) = %q; want %q", tt.locale, got, tt.expected)
		}
	}
}

func TestOSLocaleCachedAcrossCalls(t *testing.T) {
	origDetector := osLocaleDetector
	origOnce := &osLocaleOnce
	_ = origOnce
	t.Cleanup(func() {
		osLocaleDetector = origDetector
		osLocaleOnce = sync.Once{}
		cachedOSLocale = ""
		SetLanguage("System Default")
	})

	var calls atomic.Int32
	osLocaleOnce = sync.Once{}
	cachedOSLocale = ""
	osLocaleDetector = func() string {
		calls.Add(1)
		return "de-DE"
	}

	SetLanguage("System Default")

	for i := 0; i < 100; i++ {
		if got := T("Preferences"); got == "" || got == "Preferences" {
			t.Fatalf("expected German translation for Preferences, got %q", got)
		}
		_ = Tf("Are you sure you want to delete {{.Description}}?", map[string]any{"Description": "x"})
		_ = TMap("UnknownKey", map[string]string{"de": "DeutschWert"})
		_ = N("Preferences", 1)
	}

	// Switch to explicit language and back to System Default — OS locale must stay cached.
	SetLanguage("fr")
	_ = T("Preferences")
	SetLanguage("System Default")
	_ = T("Preferences")

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected OS locale detector to run exactly once, ran %d times", got)
	}
}
