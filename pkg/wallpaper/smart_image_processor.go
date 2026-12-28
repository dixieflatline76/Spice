package wallpaper

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"sync"
	"time"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util/log"
	pigo "github.com/esimov/pigo/core"
)

// SmartImageProcessor is an image processor that uses smart cropping.
type SmartImageProcessor struct {
	os        OS
	resampler imaging.ResampleFilter //moved to struct level
	pigo      *pigo.Pigo
	config    *Config
	// Diagnostics (guarded by statsMu across concurrent pipeline workers)
	statsMu   sync.Mutex
	lastStats FaceDetectionStats
}

// FaceDetectionStats holds diagnostic data about the last face detection run.
type FaceDetectionStats struct {
	Found      bool
	Q          float32
	Rect       image.Rectangle
	Scale      int
	Processing time.Duration
}

// GetLastStats returns the diagnostics from the last fit operation.
func (c *SmartImageProcessor) GetLastStats() FaceDetectionStats {
	c.statsMu.Lock()
	defer c.statsMu.Unlock()
	return c.lastStats
}

func (c *SmartImageProcessor) setLastStats(stats FaceDetectionStats) {
	c.statsMu.Lock()
	c.lastStats = stats
	c.statsMu.Unlock()
}

// NewSmartImageProcessor creates a new processor instance.
func NewSmartImageProcessor(os OS, config *Config, pigo *pigo.Pigo) *SmartImageProcessor {
	return &SmartImageProcessor{
		os:        os,
		config:    config,
		pigo:      pigo,
		resampler: imaging.Lanczos,
	}
}

// DecodeImage decodes an image from a byte slice with context awareness.
func (c *SmartImageProcessor) DecodeImage(ctx context.Context, imgBytes []byte, contentType string) (image.Image, string, error) {
	var img image.Image
	var err error
	var ext string

	if err := checkContext(ctx); err != nil { //keep the checkContext helper
		return nil, "", err
	}

	switch contentType {
	case "image/png":
		img, err = png.Decode(bytes.NewReader(imgBytes))
		ext = "png"
	case "image/jpeg":
		img, err = jpeg.Decode(bytes.NewReader(imgBytes))
		ext = "jpg"
	default:
		img, ext, err = image.Decode(bytes.NewReader(imgBytes))
	}
	if err != nil {
		return nil, ext, fmt.Errorf("decoding image: %w", err)
	}

	if err := checkContext(ctx); err != nil { // Keep context checks
		return nil, "", err
	}
	return img, ext, nil
}

// EncodeImage encodes an image to a byte slice with context awareness.
func (c *SmartImageProcessor) EncodeImage(ctx context.Context, img image.Image, contentType string) ([]byte, error) {
	var buf bytes.Buffer
	var err error

	if err := checkContext(ctx); err != nil { // Keep context checks
		return nil, err
	}

	switch contentType {
	case "image/png":
		err = png.Encode(&buf, img)
	case "image/jpeg":
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: c.config.GetTuning().effectiveEncodingQuality()})
	default:
		return nil, fmt.Errorf("unsupported format: %s", contentType)
	}

	if err != nil {
		return nil, fmt.Errorf("encoding image: %w", err)
	}

	if err := checkContext(ctx); err != nil { // Keep context checks
		return nil, err
	}

	return buf.Bytes(), nil
}

// CheckCompatibility checks if an image of given dimensions is compatible with Smart Fit settings.
func (c *SmartImageProcessor) CheckCompatibility(imgWidth, imgHeight, systemWidth, systemHeight int) error {
	mode := c.config.GetSmartFitMode()

	if mode == SmartFitOff {
		return nil
	}

	if imgWidth <= 0 || imgHeight <= 0 || systemWidth <= 0 || systemHeight <= 0 {
		return nil // Assume compatible if dimensions are missing/invalid (prevents test regressions)
	}

	// 1. Strict Resolution Floor (Never Upscale)
	if imgWidth < systemWidth || imgHeight < systemHeight {
		log.Debugf("SmartFit: Image too small (%dx%d vs %dx%d)", imgWidth, imgHeight, systemWidth, systemHeight)
		return fmt.Errorf("insufficient size: image resolution too low (%dx%d < %dx%d)", imgWidth, imgHeight, systemWidth, systemHeight)
	}

	// 2. Orientation-Symmetric Multiplicative Crop-Loss Tolerance
	return c.checkAspectCompatibilityForMode(mode, imgWidth, imgHeight, systemWidth, systemHeight)
}

// calculateShapeFit returns the display-relative aspect ratio similarity in (0.0, 1.0]:
//
//	shapeFit = min(A_img / A_sys, A_sys / A_img)
//
// Shared by SmartImageProcessor (where 1 - shapeFit is full-bleed crop loss) and VirtualFramer
// (where 1 - shapeFit is the fraction of the target screen left as gallery wall).
func calculateShapeFit(imgWidth, imgHeight, systemWidth, systemHeight int) float64 {
	if imgWidth <= 0 || imgHeight <= 0 || systemWidth <= 0 || systemHeight <= 0 {
		return 0
	}
	imageAspect := float64(imgWidth) / float64(imgHeight)
	systemAspect := float64(systemWidth) / float64(systemHeight)
	return math.Min(imageAspect/systemAspect, systemAspect/imageAspect)
}

// calculateCropLoss returns the fraction [0.0, 1.0) of image area discarded by a full-bleed
// aspect-fill crop onto (systemWidth x systemHeight). Unlike additive |A_sys - A_img|, this
// metric is symmetric across landscape (e.g. 21.5:9, 16:9) and portrait (e.g. 10:16) displays.
func calculateCropLoss(imgWidth, imgHeight, systemWidth, systemHeight int) float64 {
	if imgWidth <= 0 || imgHeight <= 0 || systemWidth <= 0 || systemHeight <= 0 {
		return 0
	}
	return 1.0 - calculateShapeFit(imgWidth, imgHeight, systemWidth, systemHeight)
}

// checkAspectCompatibility evaluates only the crop-loss / orientation policy (independent of the
// pre-flight Never-Upscale resolution floor) so decorators like VirtualFramer can query aspect
// compatibility during FitImage without duplicating TuningConfig math or downcasting.
func (c *SmartImageProcessor) checkAspectCompatibility(imgWidth, imgHeight, systemWidth, systemHeight int) error {
	mode := SmartFitNormal
	if c.config != nil && c.config.Preferences != nil {
		mode = c.config.GetSmartFitMode()
	}
	return c.checkAspectCompatibilityForMode(mode, imgWidth, imgHeight, systemWidth, systemHeight)
}

func (c *SmartImageProcessor) checkAspectCompatibilityForMode(mode SmartFitMode, imgWidth, imgHeight, systemWidth, systemHeight int) error {
	if mode == SmartFitOff || imgWidth <= 0 || imgHeight <= 0 || systemWidth <= 0 || systemHeight <= 0 {
		return nil
	}

	cropLoss := calculateCropLoss(imgWidth, imgHeight, systemWidth, systemHeight)

	// "Quality" Mode (SmartFitNormal)
	if mode == SmartFitNormal {
		return c.checkQualityModeCompatibility(imgWidth, imgHeight, systemWidth, systemHeight, cropLoss)
	}

	// "Flexibility" Mode (SmartFitAggressive)
	if mode == SmartFitAggressive {
		return c.checkFlexibilityModeCompatibility(imgWidth, imgHeight, systemWidth, systemHeight, cropLoss)
	}

	return nil
}

// orientationSign classifies aspect geometry as +1 (landscape), -1 (portrait), or 0 (1:1 square).
func orientationSign(w, h int) int {
	if w > h {
		return 1
	}
	if w < h {
		return -1
	}
	return 0
}

func (c *SmartImageProcessor) checkQualityModeCompatibility(imgWidth, imgHeight, systemWidth, systemHeight int, cropLoss float64) error {
	tuning := c.config.GetTuning()
	maxLoss := tuning.effectiveMaxQualityCropLoss()

	// Quality Mode requires strictly matching orientation (blocks 1:1 squares on non-square
	// displays and blocks opposite-orientation images so they frame or skip cleanly).
	if orientationSign(imgWidth, imgHeight) != orientationSign(systemWidth, systemHeight) {
		return fmt.Errorf("incompatible orientation for Quality mode (%dx%d vs %dx%d)", imgWidth, imgHeight, systemWidth, systemHeight)
	}

	if cropLoss > maxLoss {
		return fmt.Errorf("crop loss too large for Quality mode (%.1f%% > %.1f%%)", cropLoss*100, maxLoss*100)
	}
	return nil
}

func (c *SmartImageProcessor) checkFlexibilityModeCompatibility(imgWidth, imgHeight, systemWidth, systemHeight int, cropLoss float64) error {
	// Flexibility Mode supports non-opposite orientation (down to 1:1 Square on 21.5:9 / 16:9 / 10:16,
	// and down to 5:4 on 32:9 super-ultrawides), while blocking opposite-orientation slivers.
	if orientationSign(imgWidth, imgHeight)*orientationSign(systemWidth, systemHeight) < 0 {
		return fmt.Errorf("incompatible opposite orientation for Flexibility mode (%dx%d vs %dx%d)", imgWidth, imgHeight, systemWidth, systemHeight)
	}

	maxLoss := c.config.GetTuning().effectiveFlexibilityAbsoluteMaxLoss()

	log.Debugf("SmartFit [Flexibility]: Check (Src: %dx%d, Tgt: %dx%d, MaxLoss: %.1f%%, CropLoss: %.1f%%)",
		imgWidth, imgHeight, systemWidth, systemHeight, maxLoss*100, cropLoss*100)

	if cropLoss > maxLoss {
		return fmt.Errorf("image crop loss not compatible (%.1f%% > limit %.1f%%)", cropLoss*100, maxLoss*100)
	}
	return nil
}

// FitImage fits an image with context awareness.
func (c *SmartImageProcessor) FitImage(ctx context.Context, img image.Image, targetWidth, targetHeight int, opts provider.TuningOptions) (image.Image, error) {
	if c.config.GetSmartFitMode() == SmartFitOff {
		c.setLastStats(FaceDetectionStats{})
		return img, nil
	}

	systemWidth := targetWidth
	systemHeight := targetHeight

	if err := checkContext(ctx); err != nil {
		return nil, err
	}

	imageWidth := img.Bounds().Dx()
	imageHeight := img.Bounds().Dy()

	// Perfect fits or exact aspect checks
	systemAspect := float64(systemWidth) / float64(systemHeight)
	imageAspect := float64(imageWidth) / float64(imageHeight)

	if imageWidth == systemWidth && imageHeight == systemHeight {
		return img, nil
	}

	r := &resizer{resampler: c.resampler}
	if imageAspect == systemAspect {
		resizedImg := r.resizeWithContext(ctx, img, uint(systemWidth), uint(systemHeight)) //nolint:gosec
		if resizedImg == nil {
			return nil, ctx.Err()
		}
		return resizedImg, nil
	}

	// --- CROP LOGIC START ---
	var stats FaceDetectionStats
	start := time.Now()
	defer func() {
		stats.Processing = time.Since(start)
		c.setLastStats(stats)
	}()

	// 1. Analysis Phase
	faceFound, faceBox, faceQ, faceScale, err := c.analyzeFace(img)
	if err != nil {
		log.Debugf("Face Logic: %v", err) // Log error but proceed (not fatal)
	} else if faceFound {
		stats.Found = true
		stats.Rect = faceBox
		stats.Q = faceQ
		stats.Scale = faceScale
	}

	// Calculate Energy (needed for Flexible mode fallbacks and feet guard only when AnchorAuto)
	var energy float64
	var energyErr error
	if shouldCalculateEnergyForAnchor(opts.Anchor) {
		energy, energyErr = c.calculateImageEnergy(ctx, img)
	}

	// 2. Gate Checks - REPLACED BY CheckCompatibility (unifying internal and external checks)
	// FitImage does not gatekeep crop loss so manual Tune Image overrides (e.g. Force Frame Off) can still crop.

	// 3. Strategy Selection
	strategy := c.selectStrategy(img, faceFound, faceBox, energy, energyErr, opts.Anchor)

	// 4. Execution
	return strategy.Apply(ctx, img, systemWidth, systemHeight, c)
}

func shouldCalculateEnergyForAnchor(anchor provider.CropAnchor) bool {
	return anchor == provider.AnchorAuto
}

func (c *SmartImageProcessor) analyzeFace(img image.Image) (bool, image.Rectangle, float32, int, error) {
	if (!c.config.GetFaceCropEnabled() && !c.config.GetFaceBoostEnabled()) || c.pigo == nil {
		return false, image.Rectangle{}, 0, 0, nil
	}

	fb, q, scale, err := c.findBestFaceWithStats(img)
	if err != nil {
		return false, image.Rectangle{}, 0, 0, err
	}

	log.Debugf("Face Logic: Found face (Q:%.1f)", q)
	return true, fb, q, scale, nil
}

func (c *SmartImageProcessor) selectStrategy(img image.Image, faceFound bool, faceBox image.Rectangle, energy float64, energyErr error, anchor provider.CropAnchor) CropStrategy {
	tuning := c.config.GetTuning()
	// Anchor Blend (highest priority when set)
	if anchor > provider.AnchorAuto {
		// Compute natural center
		var naturalCenter image.Point
		if faceFound {
			naturalCenter = image.Point{
				X: faceBox.Min.X + faceBox.Dx()/2,
				Y: faceBox.Min.Y + faceBox.Dy()/2,
			}
		} else {
			naturalCenter = image.Point{
				X: img.Bounds().Dx() / 2,
				Y: img.Bounds().Dy() / 2,
			}
		}

		cx, cy := anchor.Center()
		anchorPt := image.Point{
			X: int(cx * float64(img.Bounds().Dx())),
			Y: int(cy * float64(img.Bounds().Dy())),
		}

		weight := tuning.AnchorBlendNoFace
		if faceFound {
			weight = tuning.AnchorBlendFace
		}

		blended := image.Point{
			X: int(float64(naturalCenter.X)*(1-weight) + float64(anchorPt.X)*weight),
			Y: int(float64(naturalCenter.Y)*(1-weight) + float64(anchorPt.Y)*weight),
		}

		log.Debugf("SmartFit: Anchor Blend → anchor=%v weight=%.0f%% natural=%v result=%v",
			anchor, weight*100, naturalCenter, blended)
		return &SmartPanStrategy{Center: blended}
	}

	// Flexibility Mode Low Energy Fallback
	if c.config.GetSmartFitMode() == SmartFitAggressive {
		if !faceFound && energyErr == nil && energy < tuning.MinEnergyThreshold {
			log.Debugf("SmartFit [Flexibility]: Energy %.4f too low (Flat Image). Fallback to Center.", energy)
			center := image.Point{X: img.Bounds().Dx() / 2, Y: img.Bounds().Dy() / 2}
			return &SmartPanStrategy{Center: center}
		}
	}

	if faceFound {
		if c.config.GetFaceCropEnabled() {
			return &FaceCropStrategy{FaceBox: faceBox}
		}
		// Face Boost
		center := image.Point{X: faceBox.Min.X + faceBox.Dx()/2, Y: faceBox.Min.Y + faceBox.Dy()/2}
		return &SmartPanStrategy{Center: center}
	}

	return &EntropyCropStrategy{FaceFound: faceFound, Energy: energy}
}

// cropAroundFace calculates the crop rectangle centered on the face.
func (c *SmartImageProcessor) cropAroundFace(imgBounds image.Rectangle, faceBox image.Rectangle, targetWidth, targetHeight int) image.Rectangle {
	faceCenter := faceBox.Min.Add(faceBox.Size().Div(2))

	targetAspect := float64(targetWidth) / float64(targetHeight)

	// Calculate crop size based on image bounds and target aspect
	var cropWidth, cropHeight int

	if float64(imgBounds.Dx())/float64(imgBounds.Dy()) > targetAspect {
		// Image is wider than target
		cropHeight = imgBounds.Dy()
		cropWidth = int(float64(cropHeight) * targetAspect)
	} else {
		// Image is taller than target
		cropWidth = imgBounds.Dx()
		cropHeight = int(float64(cropWidth) / targetAspect)
	}

	// Center crop on face
	minX := faceCenter.X - cropWidth/2
	minY := faceCenter.Y - cropHeight/2
	maxX := minX + cropWidth
	maxY := minY + cropHeight

	// Adjust to stay within bounds
	if minX < imgBounds.Min.X {
		diff := imgBounds.Min.X - minX
		minX += diff
		maxX += diff
	}
	if minY < imgBounds.Min.Y {
		diff := imgBounds.Min.Y - minY
		minY += diff
		maxY += diff
	}
	if maxX > imgBounds.Max.X {
		diff := maxX - imgBounds.Max.X
		minX -= diff
		maxX -= diff
	}
	if maxY > imgBounds.Max.Y {
		diff := maxY - imgBounds.Max.Y
		minY -= diff
		maxY -= diff
	}

	return image.Rect(minX, minY, maxX, maxY)
}

// resizer implements the smartcrop.Resizer interface and adds context awareness.
type resizer struct {
	resampler imaging.ResampleFilter
}

// Resize *doesn't* take a context here.  The smartcrop.Resizer interface doesn't
// support contexts.  We handle cancellation in ResizeWithContext.
func (r *resizer) Resize(img image.Image, width, height uint) image.Image {
	//nolint:gosec // G115: integer overflow conversion (uint -> int). Images > 2B pixels unlikely.
	return imaging.Resize(img, int(width), int(height), r.resampler)
}

// resizeWithContext performs the resize operation with context awareness.
func (r *resizer) resizeWithContext(ctx context.Context, img image.Image, width, height uint) image.Image {
	resultChan := make(chan image.Image, 1)

	go func() {
		//nolint:gosec // G115: integer overflow conversion (uint -> int). Images > 2B pixels unlikely.
		resultChan <- imaging.Resize(img, int(width), int(height), r.resampler)
	}()

	select {
	case <-ctx.Done():
		return nil // Return nil if context is canceled.
	case result := <-resultChan:
		return result
	}
}

func checkContext(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

func (c *SmartImageProcessor) findBestFace(img image.Image) (image.Rectangle, error) {
	rect, _, _, err := c.findBestFaceWithStats(img)
	return rect, err
}

func (c *SmartImageProcessor) findBestFaceWithStats(img image.Image) (image.Rectangle, float32, int, error) {
	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()

	// pigo needs grayscale image data.
	// We convert to NRGBA first to ensure consistent pixel access across different image formats (YCbCr, etc.)
	nrgba := imaging.Clone(img)
	pixels := pigo.RgbToGrayscale(nrgba)

	// Determine dynamic MaxSize based on image dimensions
	minDimension := width
	if height < width {
		minDimension = height
	}

	tuning := c.config.GetTuning()
	cascadeScale := tuning.FaceScaleFactor
	if cascadeScale <= 1.0 {
		cascadeScale = 1.1
	}

	params := pigo.CascadeParams{
		MinSize:     int(float64(minDimension) * (float64(tuning.FaceDetectMinSizePct) / 100.0)), // Configurable min size
		MaxSize:     minDimension,                                                                // Allow faces up to the full image size
		ShiftFactor: tuning.FaceDetectShift,
		ScaleFactor: cascadeScale,
		ImageParams: pigo.ImageParams{
			Pixels: pixels,
			Rows:   height,
			Cols:   width,
			Dim:    width,
		},
	}

	dets := c.pigo.RunCascade(params, 0.0)

	// Now, cluster the results
	dets = c.pigo.ClusterDetections(dets, tuning.FaceIoUThreshold) // Centralized threshold

	var bestDet pigo.Detection
	var maxScore float32 = -1.0
	found := false

	// Debug: Log all raw detections to help tune thresholds for tilted or difficult faces
	log.Debugf("--- RAW PIGO DETECTIONS ---")
	for _, d := range dets {
		log.Debugf("Raw Det: %v (Q: %.2f)", d, d.Q)
	}
	log.Debugf("---------------------------")

	bottomEdgeThreshold := int(float64(height) * tuning.FaceBottomEdgeThreshold)

	confThreshold := float32(tuning.effectiveFaceDetectConfidence())

	for _, det := range dets {
		// 1. Confidence Floor: Filter out clear noise (phantom faces/shadows)
		if det.Q < confThreshold {
			continue
		}

		// 2. Edge Safety: Discard low-confidence detections in the bottom section of the frame.
		// Real subject faces are rarely at the literal bottom edge of a high-quality wallpaper.
		// Holistic (v1.6.2.2): We expand this "danger zone" to the bottom 30% for low-confidence hits.
		if det.Row > bottomEdgeThreshold && det.Q < tuning.FaceBottomEdgeMinQ {
			log.Debugf("Face Logic: Discarded bottom-edge detection with low confidence (Q: %.2f)", det.Q)
			continue
		}

		// 3. Confidence-Weighted Selection (Q * Scale):
		// This ensures a high-confidence mid-sized face wins over a low-confidence large blob.
		score := det.Q * float32(det.Scale)
		if score > maxScore {
			maxScore = score
			bestDet = det
			found = true
		}
	}

	if !found {
		return image.Rectangle{}, 0, 0, fmt.Errorf("no face found")
	}

	// Determine boost parameters
	// Strength 0 (Standard) -> 1.5
	scaleFactor := 1.5

	// Expand the box by ensuring we cover the whole face (forehead, chin, etc.)
	// pigo often detects just the "core" (eyes/nose/mouth)
	expandedScale := int(float64(bestDet.Scale) * scaleFactor)

	// Convert pigo's detection (col, row, scale) to a standard image.Rectangle
	faceBox := image.Rect(
		bestDet.Col-expandedScale/2,
		bestDet.Row-expandedScale/2,
		bestDet.Col+expandedScale/2,
		bestDet.Row+expandedScale/2,
	)

	// Clamp to image bounds
	faceBox = faceBox.Intersect(img.Bounds())

	return faceBox, bestDet.Q, bestDet.Scale, nil
}

// smartPanAndResize crops the image to the maximum size that fits the target aspect ratio,
// centered on the given point, and then resizes it to the target dimensions.
func (c *SmartImageProcessor) smartPanAndResize(ctx context.Context, img image.Image, center image.Point, targetWidth, targetHeight int) (image.Image, error) {
	// 1. Calculate the maximum possible crop size for the target aspect ratio
	imgBounds := img.Bounds()
	targetAspect := float64(targetWidth) / float64(targetHeight)
	var cropWidth, cropHeight int

	if float64(imgBounds.Dx())/float64(imgBounds.Dy()) > targetAspect {
		// Image is wider than target: Height is the limiting factor
		cropHeight = imgBounds.Dy()
		cropWidth = int(float64(cropHeight) * targetAspect)
	} else {
		// Image is taller than target: Width is the limiting factor
		cropWidth = imgBounds.Dx()
		cropHeight = int(float64(cropWidth) / targetAspect)
	}

	// 2. Center this max crop on the smart center
	minX := center.X - cropWidth/2
	minY := center.Y - cropHeight/2
	maxX := minX + cropWidth
	maxY := minY + cropHeight

	// 3. Adjust to stay within bounds (clamp)
	if minX < imgBounds.Min.X {
		diff := imgBounds.Min.X - minX
		minX += diff
		maxX += diff
	}
	if minY < imgBounds.Min.Y {
		diff := imgBounds.Min.Y - minY
		minY += diff
		maxY += diff
	}
	if maxX > imgBounds.Max.X {
		diff := maxX - imgBounds.Max.X
		minX -= diff
		maxX -= diff
	}
	if maxY > imgBounds.Max.Y {
		diff := maxY - imgBounds.Max.Y
		minY -= diff
		maxY -= diff
	}

	finalCrop := image.Rect(minX, minY, maxX, maxY)
	log.Debugf("Smart Pan: ImgBounds %v, TargetAspect %.2f, SmartCenter %v", imgBounds, targetAspect, center)
	log.Debugf("Smart Pan: Calculated Max Crop %dx%d", cropWidth, cropHeight)
	log.Debugf("Smart Pan: Final Crop %v (Size: %dx%d)", finalCrop, finalCrop.Dx(), finalCrop.Dy())

	// Crop and resize the image.
	type SubImager interface {
		SubImage(r image.Rectangle) image.Image
	}
	img = img.(SubImager).SubImage(finalCrop)

	r := &resizer{resampler: c.resampler}
	// Use the context-aware resize.
	//nolint:gosec // G115: integer overflow conversion (uint -> int). Images > 2B pixels unlikely.
	resizedImg := r.resizeWithContext(ctx, img, uint(targetWidth), uint(targetHeight))

	if resizedImg == nil {
		return nil, ctx.Err() // Context was canceled during resize.
	}

	return resizedImg, nil
}

// calculateImageEnergy calculates the standard deviation of luminance (entropy proxy).
func (c *SmartImageProcessor) calculateImageEnergy(ctx context.Context, img image.Image) (float64, error) {
	if err := checkContext(ctx); err != nil {
		return 0, err
	}

	// Resize to a small thumbnail for performance
	thumb := imaging.Resize(img, c.config.GetTuning().effectiveEnergyThumbSize(), 0, imaging.Box)

	bounds := thumb.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	var sum, sumSq float64
	var count float64

	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			p := thumb.At(x, y)
			r, g, b, _ := p.RGBA()
			// Luminance formula (0-1 range)
			lum := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 65535.0

			sum += lum
			sumSq += lum * lum
			count++
		}
	}

	if count == 0 {
		return 0, nil
	}

	mean := sum / count
	variance := (sumSq / count) - (mean * mean)
	if variance < 0 {
		variance = 0
	}
	return math.Sqrt(variance), nil
}
