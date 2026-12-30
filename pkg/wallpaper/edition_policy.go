package wallpaper

import (
	"errors"

	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

const (
	// LiteMaxActiveMuseums is the maximum number of active museum collections in Spice Lite.
	LiteMaxActiveMuseums = 1
	// LiteMaxActiveLocalFolders is the maximum number of active local folders in Spice Lite.
	LiteMaxActiveLocalFolders = 1
	// LiteMaxActiveWallhavenQueries is the maximum number of active public Wallhaven searches in Spice Lite.
	LiteMaxActiveWallhavenQueries = 1

	// QuotaGroupMuseum groups all curated museum providers under a shared active cap in Spice Lite.
	QuotaGroupMuseum = "museum"
	// QuotaGroupLocalFolder caps active LocalFolder sources in Spice Lite.
	QuotaGroupLocalFolder = "localfolder"
	// QuotaGroupWallhaven caps active public Wallhaven searches in Spice Lite.
	QuotaGroupWallhaven = "wallhaven"
)

// ErrEditionLimit is returned when an operation exceeds Spice Lite edition allowances.
var ErrEditionLimit = errors.New("feature or limit requires Spice Full Edition")

var canonicalMuseumProviders = map[string]bool{
	"MetMuseum":             true,
	"ArtInstituteChicago":   true,
	"Rijksmuseum":           true,
	"ClevelandMuseum":       true,
	"Getty":                 true,
	"NationalPalaceMuseum":  true,
	"StatensMuseumForKunst": true,
}

// EditionPolicy is a pure, lock-free domain policy governing Full vs. Spice Lite behavior.
type EditionPolicy struct {
	Lite bool
}

// DefaultEditionPolicy returns the EditionPolicy compiled into this binary.
func DefaultEditionPolicy() EditionPolicy {
	return EditionPolicy{Lite: config.IsLite()}
}

// IsDisplayPinningAllowed reports whether per-display source pinning is available.
func (p EditionPolicy) IsDisplayPinningAllowed() bool {
	return !p.Lite
}

// IsFrameToggleShortcutAllowed reports whether the per-display virtual frame shortcut is available.
func (p EditionPolicy) IsFrameToggleShortcutAllowed() bool {
	return true
}

// IsFocusModeAllowed reports whether Focus Mode (instant distraction-free screen swap) is available.
func (p EditionPolicy) IsFocusModeAllowed() bool {
	return !p.Lite
}

// IsMCPAllowed reports whether the built-in MCP server endpoint is available.
func (p EditionPolicy) IsMCPAllowed() bool {
	return !p.Lite
}

// IsAskChilliAllowed reports whether Ask Chilli (natural-language wallpaper search & control) is available.
func (p EditionPolicy) IsAskChilliAllowed() bool {
	return !p.Lite
}

// IsProviderAllowed reports whether providerID can fetch images or accept new queries.
func (p EditionPolicy) IsProviderAllowed(providerID string) bool {
	if !p.Lite {
		return true
	}
	return providerID != "GooglePhotos" && providerID != "Pexels"
}

// IsProviderSyncAllowed reports whether background user-collection sync (e.g. Wallhaven Syncer)
// is permitted for providerID. Remote curated manifest sync for museums stays permitted.
func (p EditionPolicy) IsProviderSyncAllowed(providerID string) bool {
	if !p.Lite {
		return true
	}
	return p.IsProviderAllowed(providerID) && providerID != "Wallhaven"
}

// IsWallhavenQueryAllowed reports whether a Wallhaven query is allowed in this edition.
// Managed user collection queries require Full Edition; public SFW searches remain open.
func (p EditionPolicy) IsWallhavenQueryAllowed(q ImageQuery) bool {
	if !p.Lite || q.Provider != "Wallhaven" {
		return true
	}
	return !q.Managed
}

// IsMuseumProvider reports whether providerID is a curated museum provider, consulting
// optional runtime providerTypes first and falling back to Spice's canonical museum set.
func (p EditionPolicy) IsMuseumProvider(providerID string, providerTypes map[string]provider.ProviderType) bool {
	if providerTypes != nil {
		if pt, ok := providerTypes[providerID]; ok {
			return pt == provider.TypeMuseum
		}
	}
	return canonicalMuseumProviders[providerID]
}

// QuotaGroup returns the shared quota bucket key and maximum simultaneously active queries
// (0 = unlimited) for providerID under this EditionPolicy.
func (p EditionPolicy) QuotaGroup(providerID string, providerTypes map[string]provider.ProviderType) (group string, maxActive int) {
	if !p.Lite {
		return "", 0
	}
	if p.IsMuseumProvider(providerID, providerTypes) {
		return QuotaGroupMuseum, LiteMaxActiveMuseums
	}
	switch providerID {
	case LocalFolderProviderID:
		return QuotaGroupLocalFolder, LiteMaxActiveLocalFolders
	case "Wallhaven":
		return QuotaGroupWallhaven, LiteMaxActiveWallhavenQueries
	default:
		return "", 0
	}
}

// EffectiveQueries returns a non-destructive, deep-copied view of queries with edition limits applied.
// In Full Edition it returns a deep copy of queries unchanged.
// In Spice Lite it excludes locked providers and managed Wallhaven collections, clears TargetMonitors,
// and enforces per-group active caps defined by QuotaGroup without mutating input.
func (p EditionPolicy) EffectiveQueries(queries []ImageQuery, providerTypes map[string]provider.ProviderType) []ImageQuery {
	if !p.Lite {
		return cloneImageQueries(queries)
	}

	out := make([]ImageQuery, 0, len(queries))
	activeByGroup := make(map[string]int, 3)

	for _, raw := range queries {
		if !p.IsProviderAllowed(raw.Provider) {
			continue
		}
		if !p.IsWallhavenQueryAllowed(raw) {
			continue
		}

		q := cloneImageQuery(raw)
		q.TargetMonitors = nil

		if q.Active {
			if group, maxActive := p.QuotaGroup(q.Provider, providerTypes); maxActive > 0 {
				if activeByGroup[group] < maxActive {
					activeByGroup[group]++
				} else {
					q.Active = false
				}
			}
		}

		out = append(out, q)
	}

	return out
}

// EffectiveActiveQueries returns only the active queries after applying edition limits.
func (p EditionPolicy) EffectiveActiveQueries(queries []ImageQuery, providerTypes map[string]provider.ProviderType) []ImageQuery {
	effective := p.EffectiveQueries(queries, providerTypes)
	active := make([]ImageQuery, 0, len(effective))
	for _, q := range effective {
		if q.Active {
			active = append(active, q)
		}
	}
	return active
}

// EffectiveActiveQueryIDs returns the set of active query IDs after applying edition limits.
func (p EditionPolicy) EffectiveActiveQueryIDs(queries []ImageQuery, providerTypes map[string]provider.ProviderType) map[string]bool {
	effective := p.EffectiveQueries(queries, providerTypes)
	active := make(map[string]bool, len(effective))
	for _, q := range effective {
		if q.Active {
			active[q.ID] = true
		}
	}
	return active
}

// seedFreshInstallQueriesForPolicy adjusts starter queries loaded from default_config.json
// on a brand-new Spice Lite install so capped QuotaGroups seed within their active limits.
func seedFreshInstallQueriesForPolicy(queries []ImageQuery, policy EditionPolicy) {
	if !policy.Lite {
		return
	}
	activeByGroup := make(map[string]int, 3)
	for i := range queries {
		if !queries[i].Active {
			continue
		}
		if group, maxActive := policy.QuotaGroup(queries[i].Provider, nil); maxActive > 0 {
			if activeByGroup[group] < maxActive {
				activeByGroup[group]++
			} else {
				queries[i].Active = false
			}
		}
	}
}
