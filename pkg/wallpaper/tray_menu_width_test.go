package wallpaper

import (
	"image"
	"strings"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMenuVisualWidth_LatinAndCJK(t *testing.T) {
	assert.Equal(t, 0, menuVisualWidth(""))
	assert.Equal(t, 35, menuVisualWidth("Display 1 (Built-in Retina Display)"))
	assert.Equal(t, 10, menuVisualWidth("故宮 (NPM)")) // 2 Han (4) + 6 ASCII = 10
	assert.Equal(t, 7, menuVisualWidth("日本語a"))      // 3 Han (6) + 1 ASCII = 7
	assert.Equal(t, 1, menuVisualWidth("e\u0301"))   // combining acute accent has 0 width
	assert.Equal(t, 6, menuVisualWidth("한글Ａ"))       // Hangul (4) + fullwidth A (2) = 6
}

func TestTruncateMenuLabel_EdgeCases(t *testing.T) {
	assert.Equal(t, "", truncateMenuLabel("hello", 0))
	assert.Equal(t, "", truncateMenuLabel("hello", -3))
	assert.Equal(t, "…", truncateMenuLabel("hello", 1))
	assert.Equal(t, "exact", truncateMenuLabel("exact", 5))
	assert.Equal(t, "short", truncateMenuLabel("short", 20))

	// Trims trailing space before ellipsis.
	got := truncateMenuLabel("Vincent van Gogh - Irises", 17)
	assert.Equal(t, "Vincent van Gogh…", got)
	assert.LessOrEqual(t, menuVisualWidth(got), 17)

	// CJK truncation must strictly respect visual column budget.
	cjk := "清明上河圖卷宋張擇端繪"
	gotCJK := truncateMenuLabel(cjk, 10)
	assert.True(t, strings.HasSuffix(gotCJK, "…"))
	assert.LessOrEqual(t, menuVisualWidth(gotCJK), 10)
}

func TestTruncateDisplayMenuLabel_PreservesClosingParen(t *testing.T) {
	// 35-col Built-in Retina Display fits untouched under the 38-col ceiling.
	retina := "Display 1 (Built-in Retina Display)"
	assert.Equal(t, retina, truncateDisplayMenuLabel(retina, trayMenuMaxWidthCols))

	// Overly long EDID name must be capped cleanly while keeping closing ')'.
	longEDID := "Display 2 (LG UltraGear OLED 45GR95QE-B Curved Gaming Monitor)"
	got := truncateDisplayMenuLabel(longEDID, trayMenuMaxWidthCols)
	assert.True(t, strings.HasSuffix(got, "…)"), "got %q", got)
	assert.LessOrEqual(t, menuVisualWidth(got), trayMenuMaxWidthCols)

	// Non-parenthesized label falls back cleanly.
	plain := "Very Long Display Name Without Parentheses At All"
	gotPlain := truncateDisplayMenuLabel(plain, 20)
	assert.True(t, strings.HasSuffix(gotPlain, "…"))
	assert.LessOrEqual(t, menuVisualWidth(gotPlain), 20)
}

func TestComputeTrayMenuTargetCols_Clamping(t *testing.T) {
	assert.Equal(t, trayMenuMinWidthCols, computeTrayMenuTargetCols(nil))
	assert.Equal(t, trayMenuMinWidthCols, computeTrayMenuTargetCols([]string{"Next Wallpaper", "Source: wallhaven"}))
	assert.Equal(t, 35, computeTrayMenuTargetCols([]string{"Next Wallpaper", "Display 1 (Built-in Retina Display)"}))
	assert.Equal(t, trayMenuMaxWidthCols, computeTrayMenuTargetCols([]string{"Display 1 (Extremely Long External Ultrawide Hardware Monitor Name)"}))
}

func TestFormatAttributionLabel_DynamicScalingAndLocales(t *testing.T) {
	origLang := i18n.GetLanguage()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	i18n.SetLanguage("en")
	assert.Equal(t, "By: Unknown", formatAttributionLabel("   ", provider.AttributionBy, 35))

	// Fits completely when targetCols is 35 (e.g., Built-in Retina Display menu).
	fit := formatAttributionLabel("Johannes Vermeer - The Milkmaid", provider.AttributionBy, 35)
	assert.Equal(t, "By: Johannes Vermeer - The Milkmaid", fit)
	assert.Equal(t, 35, menuVisualWidth(fit))

	// Truncates cleanly to match targetCols = 35 when longer.
	long := formatAttributionLabel("Katsushika Hokusai - The Great Wave off Kanagawa", provider.AttributionBy, 35)
	assert.True(t, strings.HasSuffix(long, "…"), "got %q", long)
	assert.LessOrEqual(t, menuVisualWidth(long), 35)
	assert.GreaterOrEqual(t, menuVisualWidth(long), 33)

	// AttributionIn ("In: ...") works identically.
	inLabel := formatAttributionLabel("Summer Road Trip Photographs 2026 Collection", provider.AttributionIn, 30)
	assert.True(t, strings.HasPrefix(inLabel, "In: "), "got %q", inLabel)
	assert.True(t, strings.HasSuffix(inLabel, "…"), "got %q", inLabel)
	assert.LessOrEqual(t, menuVisualWidth(inLabel), 30)

	// Guard when targetCols is smaller than prefix width: never panics and yields a 1-col truncated value.
	tiny := formatAttributionLabel("Vincent van Gogh", provider.AttributionBy, 2)
	assert.Equal(t, "By: …", tiny)

	// Chinese locale: prefix is wider (CJK), final width must still stay <= targetCols.
	i18n.SetLanguage("zh")
	zhLabel := formatAttributionLabel("清明上河圖卷宋張擇端繪超高解析度典藏版", provider.AttributionBy, 28)
	assert.True(t, strings.HasSuffix(zhLabel, "…"), "got %q", zhLabel)
	assert.LessOrEqual(t, menuVisualWidth(zhLabel), 28)
}

func findAttributionLabel(items []schema.MenuItemSchema) string {
	for _, it := range items {
		if it.IconName == "view.png" {
			return it.Label
		}
	}
	return ""
}

type titledStubProvider struct {
	StubImageProvider
	id    string
	title string
}

func (p *titledStubProvider) ID() string    { return p.id }
func (p *titledStubProvider) Name() string  { return p.title }
func (p *titledStubProvider) Title() string { return p.title }

func TestCreateTrayMenu_DynamicAttributionWidthIntegration(t *testing.T) {
	origLang := i18n.GetLanguage()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })
	i18n.SetLanguage("en")

	newTestPlugin := func(monitors []Monitor, images map[int]provider.Image, providers map[string]provider.ImageProvider) *Plugin {
		cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
		wp := &Plugin{
			cfg:       cfg,
			Monitors:  make(map[int]*MonitorController, len(monitors)),
			providers: providers,
		}
		for _, m := range monitors {
			mc := &MonitorController{
				ID:      m.ID,
				Monitor: m,
				State: &MonitorState{
					CurrentID:    images[m.ID].ID,
					CurrentImage: images[m.ID],
				},
			}
			wp.Monitors[m.ID] = mc
		}
		return wp
	}

	stubProv := func(id, title string) provider.ImageProvider {
		return &titledStubProvider{id: id, title: title}
	}

	t.Run("MultiMonitor_BuiltInRetinaScalesRootAttribution", func(t *testing.T) {
		p := stubProv("Rijksmuseum", "Rijksmuseum")
		wp := newTestPlugin(
			[]Monitor{
				{ID: 0, Name: "Built-in Retina Display", Primary: true, Rect: image.Rect(0, 0, 2880, 1800)},
				{ID: 1, Name: "DELL U2723QE", Rect: image.Rect(2880, 0, 6720, 2160)},
			},
			map[int]provider.Image{
				0: {ID: "img0", Provider: "Rijksmuseum", Attribution: "Johannes Vermeer - The Milkmaid"},
				1: {ID: "img1", Provider: "Rijksmuseum", Attribution: "Katsushika Hokusai - The Great Wave off Kanagawa"},
			},
			map[string]provider.ImageProvider{"Rijksmuseum": p},
		)

		menu := wp.CreateTrayMenu()
		require.NotNil(t, menu)
		require.Equal(t, "Display 1 (Built-in Retina Display)", menu.Items[0].Label)

		// Root attribution should NOT be chopped at 20 chars — it fits the 35-col display header cleanly!
		rootAttr := findAttributionLabel(menu.Items)
		assert.Equal(t, "By: Johannes Vermeer - The Milkmaid", rootAttr)

		// Display 2 submenu scales to its own siblings (floor 28 cols since Source: Rijksmuseum is 19 cols).
		var subMenu *schema.MenuSchema
		for _, it := range menu.Items {
			if it.Label == "Display 2 (DELL U2723QE)" {
				subMenu = it.SubMenu
			}
		}
		require.NotNil(t, subMenu)
		subAttr := findAttributionLabel(subMenu.Items)
		assert.True(t, strings.HasSuffix(subAttr, "…"), "got %q", subAttr)
		assert.LessOrEqual(t, menuVisualWidth(subAttr), trayMenuMinWidthCols)
		assert.Greater(t, menuVisualWidth(subAttr), 24, "submenu attribution should use the 28-col floor, not old 20-char cap")
	})

	t.Run("SingleMonitor_ShortProviderUsesFloor28", func(t *testing.T) {
		p := stubProv("Wallhaven", "wallhaven")
		wp := newTestPlugin(
			[]Monitor{{ID: 0, Name: "Primary", Primary: true, Rect: image.Rect(0, 0, 1920, 1080)}},
			map[int]provider.Image{
				0: {ID: "img0", Provider: "Wallhaven", Attribution: "VeryLongUploaderHandleNameExceedingFloor"},
			},
			map[string]provider.ImageProvider{"Wallhaven": p},
		)

		menu := wp.CreateTrayMenu()
		attr := findAttributionLabel(menu.Items)
		assert.True(t, strings.HasSuffix(attr, "…"), "got %q", attr)
		assert.Equal(t, trayMenuMinWidthCols, menuVisualWidth(attr))
	})

	t.Run("SingleMonitor_LongProviderScalesToProviderWidth", func(t *testing.T) {
		p := stubProv("ArtInstituteChicago", "Art Institute of Chicago")
		wp := newTestPlugin(
			[]Monitor{{ID: 0, Name: "Primary", Primary: true, Rect: image.Rect(0, 0, 1920, 1080)}},
			map[int]provider.Image{
				0: {ID: "img0", Provider: "ArtInstituteChicago", Attribution: "Georges Seurat - A Sunday on La Grande Jatte"},
			},
			map[string]provider.ImageProvider{"ArtInstituteChicago": p},
		)

		menu := wp.CreateTrayMenu()
		attr := findAttributionLabel(menu.Items)
		// "Source: Art Institute of Chicago" is 32 cols -> attribution scales to 32 cols.
		assert.True(t, strings.HasSuffix(attr, "…"), "got %q", attr)
		assert.LessOrEqual(t, menuVisualWidth(attr), 32)
		assert.GreaterOrEqual(t, menuVisualWidth(attr), 30)
	})

	t.Run("ExtremeMonitorName_CappedAtCeiling38", func(t *testing.T) {
		p := stubProv("Wallhaven", "wallhaven")
		wp := newTestPlugin(
			[]Monitor{
				{ID: 0, Name: "LG UltraGear OLED 45GR95QE-B Curved Gaming Monitor", Primary: true, Rect: image.Rect(0, 0, 3440, 1440)},
				{ID: 1, Name: "Secondary", Rect: image.Rect(3440, 0, 5360, 1080)},
			},
			map[int]provider.Image{
				0: {ID: "img0", Provider: "Wallhaven", Attribution: "Katsushika Hokusai - The Great Wave off Kanagawa"},
				1: {ID: "img1", Provider: "Wallhaven", Attribution: "Short"},
			},
			map[string]provider.ImageProvider{"Wallhaven": p},
		)

		menu := wp.CreateTrayMenu()
		require.NotEmpty(t, menu.Items)
		assert.True(t, strings.HasSuffix(menu.Items[0].Label, "…)"), "long display label must close paren cleanly: %q", menu.Items[0].Label)
		assert.LessOrEqual(t, menuVisualWidth(menu.Items[0].Label), trayMenuMaxWidthCols)

		attr := findAttributionLabel(menu.Items)
		assert.True(t, strings.HasSuffix(attr, "…"), "got %q", attr)
		assert.LessOrEqual(t, menuVisualWidth(attr), trayMenuMaxWidthCols)
		assert.GreaterOrEqual(t, menuVisualWidth(attr), trayMenuMaxWidthCols-2)
	})
}
