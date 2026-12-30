package askchilli

import (
	"fmt"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

// IdleWhisper returns Concept A's localized idle subtitle shown when the input box is empty.
func IdleWhisper() string {
	return i18n.T("Try \"Monet water lilies\", \"who painted this?\", or \"?\" · Tab switches screen")
}

func fillPromptForLocale(langCode, enPrompt, localizedPrompt string) string {
	if normalizeLocaleCode(langCode) == "en" {
		return enPrompt
	}
	return localizedPrompt
}

func buildHelpAnswerCard(topic string, ctx ParseContext) *AnswerCard {
	openHint := i18n.T("Open ->")
	tryHint := i18n.T("Try ->")

	switch topic {
	case "shortcuts":
		return &AnswerCard{
			Heading: i18n.T("Quick Bar & Keyboard Shortcuts Guide"),
			Rows: []AnswerRow{
				{
					Badge:    "HUD",
					Title:    i18n.T("Tap Left Ctrl + Left Alt (Win) or Option + Tab (Mac)"),
					Subtitle: i18n.T("Summons the non-activating Quick Bar; press Space for Ask Chilli"),
				},
				{
					Badge:    "KEYS",
					Title:    i18n.T("←/→ Prev/Next · P Pause · F Frame · ↑/↓ Fav/Block · H Focus"),
					Subtitle: i18n.T("Press Tab or 1–9 (0 = ALL) to target any connected monitor"),
				},
				{
					Badge:      "CROP",
					Title:      i18n.T("Q W E / A S D / Z X C (9-Way Crop) · G Auto Smart Crop"),
					Subtitle:   i18n.T("Or tell Chilli \"head is cut off\", \"pan up\", or \"open settings\""),
					FillPrompt: fillPromptForLocale(ctx.Language, "open preferences", i18n.T("open preferences")),
					ActionHint: openHint,
				},
			},
		}

	case "sources":
		var museums, others, unready []string
		for _, p := range ctx.Providers {
			lbl := strings.TrimSpace(p.Title)
			if lbl == "" {
				lbl = p.ID
			}
			if !p.Ready {
				unready = append(unready, lbl)
				continue
			}
			if p.StyleScores[provider.QueryStyleClassicArt] >= 80 {
				museums = append(museums, lbl)
			} else {
				others = append(others, lbl)
			}
		}
		museumLine := i18n.T("None enabled")
		if len(museums) > 0 {
			museumLine = strings.Join(museums, ", ")
		}
		otherLine := i18n.T("None enabled")
		if len(others) > 0 {
			otherLine = strings.Join(others, ", ")
		}
		cfgSub := i18n.T("All registered online catalogs are ready to search")
		if len(unready) > 0 {
			cfgSub = i18n.Tf("Needs setup in Preferences: {{.Sources}}", map[string]any{
				"Sources": strings.Join(unready, ", "),
			})
		}
		return &AnswerCard{
			Heading: i18n.T("Searchable Wallpaper Catalogs & Museums"),
			Rows: []AnswerRow{
				{
					Badge:    "ART",
					Title:    i18n.Tf("{{.Count}} Fine-Art Museum Catalogs Ready", map[string]any{"Count": len(museums)}),
					Subtitle: museumLine,
				},
				{
					Badge:    "WEB",
					Title:    i18n.Tf("{{.Count}} Photography & Digital Catalogs Ready", map[string]any{"Count": len(others)}),
					Subtitle: otherLine,
				},
				{
					Badge:      "CFG",
					Title:      i18n.T("Configure Providers, API Keys & Personal Folders"),
					Subtitle:   cfgSub,
					FillPrompt: fillPromptForLocale(ctx.Language, "open preferences", i18n.T("open preferences")),
					ActionHint: openHint,
				},
			},
		}

	case "framing":
		return &AnswerCard{
			Heading: i18n.T("Smart Fit, Zero-Upscaling & Virtual Museum Frames"),
			Rows: []AnswerRow{
				{
					Badge:    "FIT",
					Title:    i18n.T("Zero Upscaling + Face-Aware Entropy Cropping"),
					Subtitle: i18n.T("Spice never stretches undersized images above native pixels"),
				},
				{
					Badge:      "MAT",
					Title:      i18n.T("Virtual Museum Frames & Archival Mats"),
					Subtitle:   i18n.T("Frames classic paintings cleanly without destructive cropping"),
					FillPrompt: fillPromptForLocale(ctx.Language, "put a museum frame on this", i18n.T("put a museum frame on this")),
					ActionHint: tryHint,
				},
				{
					Badge:      "PAN",
					Title:      i18n.T("\"Head is cut off\" / \"Pan up\" / \"Center it\""),
					Subtitle:   i18n.T("Nudge the crop anchor on any screen or reset to Auto Smart Fit"),
					FillPrompt: fillPromptForLocale(ctx.Language, "reset crop", i18n.T("reset crop")),
					ActionHint: tryHint,
				},
			},
		}

	case "focus":
		return &AnswerCard{
			Heading: i18n.T("Focus Mode (Meetings, Coding & Screen Sharing)"),
			Rows: []AnswerRow{
				{
					Badge:      "ZEN",
					Title:      i18n.T("\"Enter Focus Mode\" / \"I'm in a meeting\""),
					Subtitle:   i18n.T("Swaps all monitors to a calm distraction-free slate backdrop"),
					FillPrompt: fillPromptForLocale(ctx.Language, "enter focus mode", i18n.T("enter focus mode")),
					ActionHint: tryHint,
				},
				{
					Badge:      "BACK",
					Title:      i18n.T("\"Exit Focus Mode\" / \"Meeting is over\""),
					Subtitle:   i18n.T("Instantly restores your active wallpapers and rotation schedule"),
					FillPrompt: fillPromptForLocale(ctx.Language, "exit focus mode", i18n.T("exit focus mode")),
					ActionHint: tryHint,
				},
			},
		}

	case "search":
		return &AnswerCard{
			Heading: i18n.T("Search, Rotation & Negative Exclusions Tips"),
			Rows: []AnswerRow{
				{
					Badge:    "SAVE",
					Title:    i18n.T("Enter = Show Right Now · Shift+Enter = Save to Rotation"),
					Subtitle: i18n.T("Or say \"add Monet paintings to my rotation\" to subscribe"),
				},
				{
					Badge:      "EXCL",
					Title:      i18n.T("\"Misty forest without people\" or \"-text -cars\""),
					Subtitle:   i18n.T("Strips unwanted tags automatically on exclusion-capable sources"),
					FillPrompt: fillPromptForLocale(ctx.Language, "misty pine forest without people", i18n.T("misty pine forest without people")),
					ActionHint: tryHint,
				},
				{
					Badge:      "CTX",
					Title:      i18n.T("\"More by this artist\" / \"More like this\" / \"Something relaxing\""),
					Subtitle:   i18n.T("Understands live screen artwork, moods, vibes & 250+ artists"),
					FillPrompt: fillPromptForLocale(ctx.Language, "something relaxing", i18n.T("something relaxing")),
					ActionHint: tryHint,
				},
			},
		}

	case "privacy":
		return &AnswerCard{
			Heading: i18n.T("100% Local, Offline & Private On-Device AI"),
			Rows: []AnswerRow{
				{
					Badge:    "FST",
					Title:    i18n.T("Stage 1: Embedded Hassil Vellum FST (< 1 ms, 0 MB Idle RAM)"),
					Subtitle: i18n.T("Parses display targets, exclusions, commands & 300+ topics locally"),
				},
				{
					Badge:    "ONNX",
					Title:    i18n.T("Stage 2: Pure-Go 6-Layer Self-Attention Bi-Encoder (~22 MB)"),
					Subtitle: i18n.T("Zero cloud LLM calls, zero prompts or telemetry ever leave your PC"),
				},
			},
		}
	}

	artEn := "Monet water lilies"
	artLoc := i18n.T("Monet water lilies")
	cmdEn := "pause rotation"
	cmdLoc := i18n.T("pause rotation")
	hasUltrawide := false
	for _, d := range ctx.Displays {
		if d.Ultrawide {
			hasUltrawide = true
			break
		}
	}
	if hasUltrawide {
		artEn = "Monet water lilies on my ultrawide"
		artLoc = i18n.T("Monet water lilies on my ultrawide")
	} else if len(ctx.Displays) > 1 {
		artEn = "Monet water lilies on display 1"
		artLoc = i18n.T("Monet water lilies on display 1")
	}
	hasPortrait := false
	for _, d := range ctx.Displays {
		if d.Portrait {
			hasPortrait = true
			break
		}
	}
	if hasPortrait {
		cmdEn = "pause vertical screen"
		cmdLoc = i18n.T("pause vertical screen")
	} else if len(ctx.Displays) > 1 {
		cmdEn = "pause display 2"
		cmdLoc = i18n.T("pause display 2")
	}
	artExample := fillPromptForLocale(ctx.Language, artEn, artLoc)
	cmdExample := fillPromptForLocale(ctx.Language, cmdEn, cmdLoc)
	return &AnswerCard{
		Heading: i18n.T("Hi! I'm Chilli — your offline wallpaper sidekick. Try asking:"),
		Rows: []AnswerRow{
			{
				Badge:      "ART",
				Title:      fmt.Sprintf("%q", artLoc),
				Subtitle:   i18n.T("Show art, moods, or photos now (Shift+Enter saves to rotation)"),
				FillPrompt: artExample,
				ActionHint: tryHint,
			},
			{
				Badge:      "INFO",
				Title:      i18n.T("\"Who painted this?\" / \"More by this artist\""),
				Subtitle:   i18n.T("Inspect live screens, open source pages, or explore similar works"),
				FillPrompt: fillPromptForLocale(ctx.Language, "who painted this wallpaper?", i18n.T("who painted this wallpaper?")),
				ActionHint: tryHint,
			},
			{
				Badge:      "CMD",
				Title:      fmt.Sprintf("%q · %s", cmdLoc, i18n.T("\"Head is cut off\" / \"I'm in a meeting\"")),
				Subtitle:   i18n.T("Control rotation, cropping, museum frames, or ask about shortcuts"),
				FillPrompt: cmdExample,
				ActionHint: tryHint,
			},
		},
	}
}

// BuildAnswerCard builds Concept A's expandable conversational drawer for read-only Q&A intents.
func BuildAnswerCard(plan CommandPlan, ctx ParseContext) *AnswerCard {
	if plan.Error != "" || len(plan.Clauses) == 0 {
		return nil
	}
	first := plan.Clauses[0]
	openCTA := i18n.T("Open Source")
	tryHint := i18n.T("Try ->")

	switch first.Action {
	case ActionHelp:
		return buildHelpAnswerCard(first.HelpTopic, ctx)

	case ActionInspect:
		if len(ctx.Displays) == 0 {
			return &AnswerCard{
				Heading: i18n.T("No active display found"),
				Rows: []AnswerRow{
					{Badge: "INFO", Title: i18n.T("No connected display is available right now.")},
				},
			}
		}
		if len(first.Displays) == 0 && len(ctx.Displays) > 1 {
			rows := make([]AnswerRow, 0, len(ctx.Displays)+1)
			var followArtist string
			var followDispNum int
			for _, d := range ctx.Displays {
				title, sub := formatInspectTitleAndSubtitle(d)
				cta := ""
				openDisp := 0
				if strings.TrimSpace(d.ViewURL) != "" {
					cta = openCTA
					openDisp = d.DisplayNumber
				}
				rows = append(rows, AnswerRow{
					Badge:       fmt.Sprintf("#%d", d.DisplayNumber),
					Title:       title,
					Subtitle:    sub,
					OpenDisplay: openDisp,
					PrimaryCTA:  cta,
				})
				if followArtist == "" {
					if clean := CleanArtistName(d.Artist); clean != "" && isClassicArtProvider(d.ProviderID, d.ProviderTitle, ctx.Providers) {
						followArtist = clean
						followDispNum = d.DisplayNumber
					}
				}
			}
			if followArtist != "" && len(rows) < 4 {
				rows = append(rows, AnswerRow{
					Badge: "MORE",
					Title: i18n.Tf("More by {{.Artist}}", map[string]any{"Artist": followArtist}),
					Subtitle: i18n.Tf("Show another work by {{.Artist}} on Display {{.ID}}", map[string]any{
						"Artist": followArtist,
						"ID":     followDispNum,
					}),
					FillPrompt: fillPromptForLocale(
						ctx.Language,
						fmt.Sprintf("show %s on display %d", followArtist, followDispNum),
						i18n.Tf("show {{.Artist}} on display {{.ID}}", map[string]any{
							"Artist": followArtist,
							"ID":     followDispNum,
						}),
					),
					ActionHint: tryHint,
				})
			}
			return &AnswerCard{
				Heading: i18n.Tf("Currently Showing Across {{.Count}} Displays:", map[string]any{
					"Count": len(ctx.Displays),
				}),
				Rows: rows,
			}
		}

		disp := findInspectedDisplay(first.Displays, ctx)
		heading := disp.Name
		if heading == "" {
			heading = i18n.Tf("Display {{.ID}}", map[string]any{"ID": disp.DisplayNumber})
		}
		if disp.Width > 0 && disp.Height > 0 {
			heading = i18n.Tf("{{.Label}} ({{.Width}}x{{.Height}}) — Currently Showing:", map[string]any{
				"Label":  heading,
				"Width":  disp.Width,
				"Height": disp.Height,
			})
		}
		title, sub := formatInspectTitleAndSubtitle(*disp)
		cta := ""
		openDisp := 0
		if strings.TrimSpace(disp.ViewURL) != "" {
			cta = openCTA
			openDisp = disp.DisplayNumber
		}
		rows := []AnswerRow{
			{
				Badge:       "NOW",
				Title:       title,
				Subtitle:    sub,
				OpenDisplay: openDisp,
				PrimaryCTA:  cta,
			},
		}
		if cleanArtist := CleanArtistName(disp.Artist); cleanArtist != "" &&
			(isClassicArtProvider(disp.ProviderID, disp.ProviderTitle, ctx.Providers) || disp.ProviderID == "") {
			rows = append(rows, AnswerRow{
				Badge: "MORE",
				Title: i18n.Tf("More by {{.Artist}}", map[string]any{"Artist": cleanArtist}),
				Subtitle: i18n.Tf("Show another work by {{.Artist}} on Display {{.ID}}", map[string]any{
					"Artist": cleanArtist,
					"ID":     disp.DisplayNumber,
				}),
				FillPrompt: fillPromptForLocale(
					ctx.Language,
					fmt.Sprintf("show %s on display %d", cleanArtist, disp.DisplayNumber),
					i18n.Tf("show {{.Artist}} on display {{.ID}}", map[string]any{
						"Artist": cleanArtist,
						"ID":     disp.DisplayNumber,
					}),
				),
				ActionHint: tryHint,
			})
		}
		return &AnswerCard{
			Heading:     heading,
			ActionLabel: cta,
			Rows:        rows,
		}

	case ActionStatus:
		var readySources []string
		for _, p := range ctx.Providers {
			if p.Ready {
				label := p.Title
				if label == "" {
					label = p.ID
				}
				readySources = append(readySources, label)
			}
		}
		freqText := i18n.T("Manual rotation")
		if ctx.FrequencyMinutes > 0 {
			freqText = i18n.Tf("Every {{.Minutes}} min", map[string]any{"Minutes": ctx.FrequencyMinutes})
		}
		if ctx.FocusModeActive {
			freqText += " · " + i18n.T("Focus Mode Active")
		} else if ctx.ActivitySuppressed {
			freqText += " · " + i18n.T("Paused for fullscreen activity")
		}
		var dispStates []string
		for _, d := range ctx.Displays {
			st := i18n.T("playing")
			if d.Paused {
				st = i18n.T("paused")
			}
			dispStates = append(dispStates, fmt.Sprintf("#%d %s", d.DisplayNumber, st))
		}
		dispLine := strings.Join(dispStates, ", ")
		if dispLine == "" {
			dispLine = i18n.T("no displays connected")
		}
		srcSub := i18n.T("None enabled")
		if len(readySources) > 0 {
			srcSub = strings.Join(readySources, ", ")
		}
		return &AnswerCard{
			Heading: i18n.T("Live Spice Wallpaper Status"),
			Rows: []AnswerRow{
				{
					Badge: "PLAY",
					Title: i18n.Tf("{{.Schedule}} · {{.Count}} active collections", map[string]any{
						"Schedule": freqText,
						"Count":    ctx.ActiveQueryCount,
					}),
					Subtitle: i18n.Tf("Screens: {{.Displays}}", map[string]any{"Displays": dispLine}),
				},
				{
					Badge:    "SRC",
					Title:    i18n.Tf("{{.Count}} searchable catalogs ready", map[string]any{"Count": len(readySources)}),
					Subtitle: srcSub,
				},
			},
		}
	default:
		return nil
	}
}

func formatInspectTitleAndSubtitle(disp DisplayDescriptor) (string, string) {
	title := strings.TrimSpace(disp.WallpaperTitle)
	if title == "" {
		if disp.ProviderTitle != "" {
			title = i18n.Tf("{{.Provider}} Wallpaper", map[string]any{"Provider": disp.ProviderTitle})
		} else {
			title = i18n.T("No active wallpaper metadata yet")
		}
	}
	var subParts []string
	if a := strings.TrimSpace(disp.Artist); a != "" {
		subParts = append(subParts, collapseSpaces(strings.ReplaceAll(a, "\n", " · ")))
	}
	if y := CleanYearDisplay(disp.Year); y != "" && !strings.Contains(disp.Artist, y) {
		subParts = append(subParts, y)
	}
	if p := strings.TrimSpace(disp.ProviderTitle); p != "" {
		subParts = append(subParts, p)
	}
	if disp.VirtualFramed {
		subParts = append(subParts, i18n.T("Virtual Museum Frame"))
	}
	if disp.Favorited {
		subParts = append(subParts, i18n.T("Favorites"))
	}
	sub := strings.Join(subParts, " · ")
	if sub == "" {
		sub = i18n.T("Local wallpaper")
	}
	return title, sub
}

func findInspectedDisplay(displays []int, ctx ParseContext) *DisplayDescriptor {
	if len(ctx.Displays) == 0 {
		return nil
	}
	if len(displays) > 0 {
		for i := range ctx.Displays {
			if ctx.Displays[i].DisplayNumber == displays[0] {
				return &ctx.Displays[i]
			}
		}
	}
	for i := range ctx.Displays {
		if ctx.Displays[i].Primary {
			return &ctx.Displays[i]
		}
	}
	return &ctx.Displays[0]
}

// BuildWhisper renders Concept A's calm single-line localized subtitle below the input.
func BuildWhisper(plan CommandPlan, ctx ParseContext) string {
	if plan.Error != "" {
		return plan.Error
	}
	if len(plan.Clauses) == 0 {
		return IdleWhisper()
	}
	if len(plan.Clauses) == 1 {
		return whisperForSingleClause(plan.Clauses[0], plan.Answer, ctx)
	}
	parts := make([]string, 0, len(plan.Clauses))
	for _, c := range plan.Clauses {
		parts = append(parts, conciseClauseSummary(c, ctx))
	}
	return strings.Join(parts, " · ")
}

func whisperForSingleClause(c ParsedClause, ans *AnswerCard, ctx ParseContext) string {
	switch c.Action {
	case ActionHelp:
		return i18n.T("Read-only guide · Click an example or press ↑/↓ + Enter")
	case ActionInspect:
		if ans != nil {
			for _, r := range ans.Rows {
				if r.OpenDisplay > 0 || r.FillPrompt != "" {
					return i18n.T("Live screen info · Click a row or press ↓/Enter to open source or explore")
				}
			}
		}
		return i18n.T("Live screen info · Read-only (Esc to close)")
	case ActionStatus:
		return i18n.T("Live Spice status · Read-only (Esc to close)")
	case ActionShowNow:
		details := clauseModifierNotes(c, ctx)
		return i18n.Tf("Show \"{{.Query}}\"{{.Details}} now · Shift+Enter saves to rotation", map[string]any{
			"Query":   c.Query,
			"Details": details,
		})
	case ActionAddQuery:
		details := clauseModifierNotes(c, ctx)
		return i18n.Tf("Add \"{{.Query}}\"{{.Details}} to rotation · Shift+Enter for one-shot", map[string]any{
			"Query":   c.Query,
			"Details": details,
		})
	default:
		tgt := targetNote(c.Displays, c.Action, ctx)
		lbl := actionDisplayLabel(c.Action)
		if c.Action == ActionCropAnchor && c.Anchor != "" {
			lbl = i18n.Tf("Crop {{.Anchor}}", map[string]any{"Anchor": anchorDisplayLabel(c.Anchor)})
		}
		return i18n.Tf("Command · {{.Action}}{{.Target}} (Enter)", map[string]any{
			"Action": lbl,
			"Target": tgt,
		})
	}
}

func clauseModifierNotes(c ParsedClause, ctx ParseContext) string {
	return sourceOrStyleNote(c) + exclusionNote(c.Exclude) + targetNote(c.Displays, c.Action, ctx)
}

func conciseClauseSummary(c ParsedClause, ctx ParseContext) string {
	tgt := targetNote(c.Displays, c.Action, ctx)
	if c.Action == ActionShowNow {
		return i18n.Tf("Show \"{{.Query}}\"{{.Target}}", map[string]any{"Query": c.Query, "Target": tgt})
	}
	if c.Action == ActionAddQuery {
		return i18n.Tf("Add \"{{.Query}}\"{{.Target}}", map[string]any{"Query": c.Query, "Target": tgt})
	}
	return actionDisplayLabel(c.Action) + tgt
}

func sourceOrStyleNote(c ParsedClause) string {
	if c.Provider != "" {
		lbl := c.ProviderTitle
		if lbl == "" {
			lbl = c.Provider
		}
		return " " + i18n.Tf("from {{.Source}}", map[string]any{"Source": lbl})
	}
	if c.Style != provider.QueryStyleAuto {
		return " (" + styleDisplayLabel(c.Style) + ")"
	}
	return ""
}

func exclusionNote(excl []string) string {
	if len(excl) == 0 {
		return ""
	}
	return " " + i18n.Tf("without {{.Terms}}", map[string]any{"Terms": strings.Join(excl, ", ")})
}

func targetNote(displays []int, action ActionKind, ctx ParseContext) string {
	disp := formatTargetDisplays(displays, action, ctx)
	if disp == "" {
		return ""
	}
	return " " + i18n.Tf("on {{.Target}}", map[string]any{"Target": disp})
}

func actionDisplayLabel(a ActionKind) string {
	switch a {
	case ActionShowNow:
		return i18n.T("Show Now")
	case ActionAddQuery:
		return i18n.T("Add New Collection")
	case ActionNext:
		return i18n.T("Next Wallpaper")
	case ActionPrev:
		return i18n.T("Prev Wallpaper")
	case ActionShuffle:
		return i18n.T("Shuffle")
	case ActionPause:
		return i18n.T("Pause Play")
	case ActionResume:
		return i18n.T("Resume Play")
	case ActionFocusOn:
		return i18n.T("Enter Focus Mode")
	case ActionFocusOff:
		return i18n.T("Exit Focus Mode")
	case ActionFavoriteAdd:
		return i18n.T("Add to Favorites")
	case ActionFavoriteRemove:
		return i18n.T("Remove from Favorites")
	case ActionBlock:
		return i18n.T("Delete And Block")
	case ActionFrameOn:
		return i18n.T("Virtual Museum Frame")
	case ActionFrameOff:
		return i18n.T("Disable Virtual Frame")
	case ActionCropAnchor:
		return i18n.T("Crop Anchor")
	case ActionOpenPrefs:
		return i18n.T("Preferences")
	case ActionOpenSource:
		return i18n.T("Open Source")
	case ActionHelp:
		return i18n.T("Help")
	case ActionInspect:
		return i18n.T("Wallpaper Info")
	case ActionStatus:
		return i18n.T("Live Spice Wallpaper Status")
	default:
		return i18n.T("Ask Chilli...")
	}
}

func styleDisplayLabel(s provider.QueryStyle) string {
	switch s {
	case provider.QueryStyleClassicArt:
		return i18n.T("Classic Art")
	case provider.QueryStylePhoto:
		return i18n.T("Photography")
	case provider.QueryStyleDigitalArt:
		return i18n.T("Digital Art")
	case provider.QueryStyleAnime:
		return i18n.T("Anime & Illustration")
	default:
		return i18n.T("Auto")
	}
}

func anchorDisplayLabel(anchor string) string {
	return strings.ReplaceAll(anchor, "_", " ")
}

func formatTargetDisplays(displays []int, action ActionKind, ctx ParseContext) string {
	if action == ActionFocusOn || action == ActionFocusOff || action == ActionOpenPrefs || action == ActionHelp || action == ActionStatus {
		return ""
	}
	if len(displays) == 0 {
		if len(ctx.Displays) <= 1 {
			return ""
		}
		return i18n.T("All Displays")
	}
	if len(displays) == 1 {
		return i18n.Tf("Display {{.ID}}", map[string]any{"ID": displays[0]})
	}
	parts := make([]string, len(displays))
	for i, d := range displays {
		parts[i] = fmt.Sprintf("%d", d)
	}
	return i18n.Tf("Displays {{.List}}", map[string]any{"List": strings.Join(parts, ", ")})
}
