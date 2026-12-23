package wikimedia

const (
	// WikimediaBaseURL is the base URL for the Wikimedia Commons API
	WikimediaBaseURL = "https://commons.wikimedia.org/w/api.php"

	// WikimediaUserAgent is the required User-Agent header for Wikimedia API requests.
	// Policy: https://meta.wikimedia.org/wiki/User-Agent_policy
	WikimediaUserAgent = "Spice-Wallpaper-App/1.0 (https://github.com/dixieflatline76/Spice; contact@dixieflatline.com)"

	// WikimediaDomainRegexp matches commons.wikimedia.org or wikipedia.org URLs
	WikimediaDomainRegexp = `^https?://(commons\.wikimedia\.org|.*\.wikipedia\.org)/.*$`

	// WikimediaCategoryRegexp matches "Category:" pattern (case insensitive)
	WikimediaCategoryRegexp = `(?i)(Category:|Category%3A)`

	// WikimediaSearchPageLimit caps category/search batch sizes to match standard provider pages
	// while continuation tokens (gcmcontinue/gsroffset) seamlessly resume on subsequent pages.
	WikimediaSearchPageLimit = "25"

	// WikimediaURLRegexp validates full Wikimedia Commons Category, Search, or Gallery URLs.
	// Matches: https://commons.wikimedia.org/wiki/... or /w/index.php?search=...
	WikimediaURLRegexp = `^(https://commons\.wikimedia\.org/(?:wiki/|w/index\.php\?)|category:|search:|file:|page:).*$`
)
