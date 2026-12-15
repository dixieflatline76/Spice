package getty

const (
	ProviderName = "Getty"

	// API endpoint
	apiEndpoint = "https://data.getty.edu/museum/collection/object/%s"

	// GettyMaxMasterIIIFDim caps uncached dynamic IIIF master renders on ultra-high-resolution
	// JPEG2000 scans (> 6000px on either axis, up to 108 MP). When native dimensions exceed this
	// threshold, Getty selects the largest native JPEG2000 DWT wavelet pyramid level ("sizes" in
	// info.json) <= 6000px so IIPImage streams a direct wavelet tier without full-canvas CPU resize
	// (preventing Varnish/Envoy ~3s mid-stream chunked transfer cutoffs / "unexpected EOF").
	GettyMaxMasterIIIFDim = 6000
)
