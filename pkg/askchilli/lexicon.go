package askchilli

import "regexp"

// Shared composable grammar building blocks so clause splitting, explicit-verb detection,
// and fallback span extraction never drift out of sync.
const (
	displayNumWordExpr    = `(?:#?\d+|one|two|three|four|five|six|seven|eight|nine)`
	displayModifierExpr   = `(?:first|1st|second|2nd|third|3rd|fourth|4th|primary|main|other|vertical|portrait|tall|landscape|horizontal|ultrawide|widescreen|wide|big|left|leftmost|right|rightmost|all|every|both)`
	wordDisplayPhraseExpr = `(?:(?:display|monitor|screen)s?\s*` + displayNumWordExpr + `|` + displayModifierExpr + `\s+(?:display|monitor|screen|one)s?|ultrawide|widescreen|both|everywhere)`
	anyDisplayPhraseExpr  = `(?:` + wordDisplayPhraseExpr + `|#\d+)`

	searchVerbLeadExpr  = `show|give|get|hook|hit|surprise|search|look\s+(?:up|for)|put|throw|pull\s+up|bring\s+up|set|display|find|load|fetch|try|browse|explore|lets\s+see|how\s+about|what\s+about|(?:im\s+)?in\s+the\s+mood\s+for|(?:im\s+)?feeling|vibe\s+with|change|switch|add|save|subscribe|rotate|keep\s+(?:showing|rotating)|follow|include`
	searchVerbAtomExpr  = `(?:show|give|get|hook|hit|surprise|search|look|put|throw|pull|bring|set|display|find|load|fetch|try|browse|explore|add|save|subscribe|rotate|keep|follow|include)`
	controlVerbLeadExpr = `next|skip|prev|previous|back|shuffle|pause|freeze|stop|hold|resume|unpause|play|enter|exit|enable|disable|turn|focus|favorite|favourite|heart|bookmark|unfavorite|unfavourite|block|ban|delete|trash|ditch|frame|unframe|crop|auto\s+crop|pan|nudge|center|centre|reset|open`
)

var (
	// Shared clause & display/action recognizers
	reDisplayAnchor       = regexp.MustCompile(`(?i)(?:\b` + wordDisplayPhraseExpr + `|(?:^|\s)#\d+)\b`)
	reLeadingAction       = regexp.MustCompile(`(?i)^(?:` + searchVerbLeadExpr + `|` + controlVerbLeadExpr + `)\b`)
	reExplicitVerb        = regexp.MustCompile(`(?i)^(?:` + searchVerbLeadExpr + `)\b`)
	reOnDisplayPrefix     = regexp.MustCompile(`(?i)^(?:on|onto|for|to|in|across)\s+(?:the\s+|my\s+)?` + anyDisplayPhraseExpr + `\s+` + searchVerbAtomExpr + `\b`)
	reFallbackDisplayPrep = regexp.MustCompile(`(?i)(?:^|\s)(?:on|onto|for|to|in)\s+(?:the\s+|my\s+)?(` + anyDisplayPhraseExpr + `)\b`)
	reFallbackShowPrefix  = regexp.MustCompile(`(?i)^(?:show\s+(?:me|us)|show|give\s+(?:me|us)|get\s+(?:me|us)|surprise\s+(?:me|us)\s+with|search\s+for|search|look\s+(?:up|for)|put\s+(?:up|on)|put|set|display|find\s+me|find|load|fetch|bring\s+up|change\s+(?:(?:my|the)\s+)?(?:(?:wallpaper|background)\s+)?to|switch\s+(?:(?:my|the)\s+)?(?:(?:wallpaper|background)\s+)?to|add|save|include)\s+`)

	// URL, exclusion, and query cleaning patterns (Unicode-aware for accented Latin, Cyrillic, and CJK)
	reURLToken           = regexp.MustCompile(`(?i)https?://\S+`)
	reExclusionClause    = regexp.MustCompile(`(?i)\b(?:without|excluding|no|minus)\s+(?:(?:any|a|an)\s+)?([\p{L}\p{N}][\p{L}\p{N}_-]*(?:\s*(?:,|or)\s*[\p{L}\p{N}][\p{L}\p{N}_-]*)*)`)
	reExclusionSplit     = regexp.MustCompile(`\s*(?:,|、|\bor\b)\s*`)
	reDashExclusion      = regexp.MustCompile(`(?i)(?:^|\s)-([\p{L}\p{N}][\p{L}\p{N}_-]*)`)
	reWrapperArtOf       = regexp.MustCompile(`(?i)^(?:(?:a|an|some|more|another|some\s+more)\s+)?(?:(?:oil|classic|museum|fine\s+art)\s+)?(?:paintings?|artworks?|art|works?|prints?)\s+(?:of|by|from)\s+(.+)$`)
	reWrapperSomethingBy = regexp.MustCompile(`(?i)^(?:(?:more|some)\s+)?(?:something|anything)\s+by\s+(.+)$`)
	reWrapperPhotoOf     = regexp.MustCompile(`(?i)^(?:(?:a|an|some|more|another|some\s+more)\s+)?(?:photos?|photographs?|photography|pictures?)\s+(?:of|by|from)\s+(.+)$`)
	reWrapperWallpaperOf = regexp.MustCompile(`(?i)^(?:(?:a|an|some|more|another|some\s+more)\s+)?(?:(?:4k|8k|hd|uhd|desktop|ultrawide|widescreen)\s+)?(?:wallpapers?|backgrounds?|images?)\s+(?:of|for|about|with|by)\s+(.+)$`)
	reTrailingFiller     = regexp.MustCompile(`(?i)(?:^|\s+)(?:(?:desktop|screen|lockscreen)\s+)?(?:wallpapers?|backgrounds?|screensavers?|images?)$`)
	reTrailingContainer  = regexp.MustCompile(`(?i)^(.+?)\s+(?:paintings|artworks|photos|photographs|pictures)$`)
	reProtectedGenreMod  = regexp.MustCompile(`(?i)\b(?:cave|oil|watercolor|watercolour|acrylic|landscape|portrait|still\s+life|abstract|street|macro|wildlife|aerial|night|astrophotography)$`)
	reLeadingQuantifier  = regexp.MustCompile(`(?i)^(?:some\s+more|a\s+few\s+more|a\s+few|a|an|some|more|another|any)\s+`)
	reLeadingSomething   = regexp.MustCompile(`(?i)^(?:something|anything)\s+(?:like\s+)?(.+)$`)

	// Conversational politeness, contractions, and question guardrail
	reLeadingPolite    = regexp.MustCompile(`(?i)^(?:(?:hey|hi|yo|sup|ok|okay)\s+chilli|chilli)\s*[,:，：]?\s+|^please\s+|^(?:can|could|would|will)\s+you\s+|^(?:can|could|may)\s+i\s+(?:get|have|see)\s+|^go\s+ahead\s+and\s+|^just\s+|^(?:i\s+(?:want|would\s+like|would\s+love)|i'(?:d|ll)\s+(?:like|love))\s+(?:to\s+(?:see|have|put|set|get|add|switch\s+to|change\s+to)|to)\s+|^let\s+me\s+see\s+`)
	reTrailingPolite   = regexp.MustCompile(`(?i)(?:,\s*|\s+)(?:right\s+now|now|please|for\s+me|immediately|asap|thanks|thank\s+you|if\s+you\s+(?:can|could))$`)
	reLeadingPunct     = regexp.MustCompile(`^[¿¡]+`)
	reTrailingPunct    = regexp.MustCompile(`[?!.,;？！。，；]+$`)
	reToRotationSpan   = regexp.MustCompile(`(?i)(?:^|\s)(?:to|into|in)\s+(?:my\s+|the\s+)?(?:(?:wallpaper|background|active)\s+)?(?:rotation|playlist|queue)(?:\b|$)`)
	reContractionLead  = regexp.MustCompile(`(?i)\b(what|who|where|how|when|which|that|it|there|let|dealer)'s\b`)
	reImContraction    = regexp.MustCompile(`(?i)\bi'm\b`)
	reNegContraction   = regexp.MustCompile(`(?i)\b(don|doesn|can|won|isn|aren|wasn|weren|shouldn|wouldn|couldn|haven|hasn|hadn)'t\b`)
	reCtrlWordPossess  = regexp.MustCompile(`(?i)\b([a-z]+)'s\b`)
	reCtrlDigitPossess = regexp.MustCompile(`(?i)\b(\d+)'s\b`)
	reQuestionChatLead = regexp.MustCompile(`(?i)^(?:what|whats|who|whos|where|wheres|when|whens|why|how|hows|which|whose|whom|is|isn|are|aren|am|was|were|do|does|doesn|did|can|could|would|will|should|may|tell\s+me|explain|thanks|thank\s+you)\b`)

	// Screen anaphora and museum attribution cleaners
	reAnaphoraArtist  = regexp.MustCompile(`(?i)^(?:(?:more|other|another|some|some\s+more|different)\s+)?(?:(?:paintings?|art|artworks?|works?|pictures?|images?|photos?|wallpapers?)\s+)?(?:(?:by|from)\s+(?:this|the|that|same|the\s+same|current|the\s+current)\s+(?:artist|painter|creator|author|photographer|master)|by\s+(?:him|her|them|whoever\s+(?:painted|made|created|shot|took)\s+(?:this|that|it))|(?:this|same|the\s+same)\s+(?:artist|painter|photographer))$`)
	reAnaphoraSimilar = regexp.MustCompile(`(?i)^(?:(?:more|some\s+more|something|anything|another(?:\s+one)?)\s+)?(?:(?:wallpapers?|art|paintings?|photos?|pictures?|images?|works?)\s+)?(?:like\s+(?:this|that|the\s+one)(?:\s+one)?|similar(?:\s+to\s+(?:this|that|the\s+one)(?:\s+one)?)?)$`)
	reAnaphoraSource  = regexp.MustCompile(`(?i)^(?:(?:more|other|another|some|some\s+more|something|anything)\s+)?(?:(?:paintings?|art|artworks?|works?|pictures?|images?|photos?|wallpapers?)\s+)?from\s+(?:(?:this|the|that|same|the\s+same|current|the\s+current)\s+(?:museum|gallery|collection|source|catalog|provider)|here)$`)
	reArtistParenBio  = regexp.MustCompile(`\s*\([^)]*\d{3,4}[^)]*\)\s*|\s*\((?:[A-Z][a-z]+(?:\s+and\s+[A-Z][a-z]+)?,\s*)?(?:born|b\.|d\.|active|c\.|ca\.|\d{3,4})[^)]*\)\s*`)
	reArtistLeadAttr  = regexp.MustCompile(`(?i)^(?:attributed\s+to|workshop\s+of|studio\s+of|circle\s+of|follower\s+of|school\s+of|manner\s+of|after)\s+`)
	reYearExtract     = regexp.MustCompile(`^(\d{4})-\d{2}-\d{2}(?:[T\s]\d{2}:\d{2}(?::\d{2})?)?`)
)
