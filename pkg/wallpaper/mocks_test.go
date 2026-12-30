package wallpaper

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"net/url"
	"os"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// MockPluginManager implements ui.PluginManager for testing
type MockPluginManager struct {
	mock.Mock
}

func (m *MockPluginManager) Register(p ui.Plugin) {
	m.Called(p)
}

func (m *MockPluginManager) Deregister(p ui.Plugin) {
	m.Called(p)
}

func (m *MockPluginManager) NotifyUser(title, message string) {
	m.Called(title, message)
}

func (m *MockPluginManager) RegisterNotifier(n ui.Notifier) {
	m.Called(n)
}

func (m *MockPluginManager) CreateMenuItem(label string, action func(), iconName string) *fyne.MenuItem {
	args := m.Called(label, action, iconName)
	if args.Get(0) == nil {
		return nil
	}
	return args.Get(0).(*fyne.MenuItem)
}

func (m *MockPluginManager) CreateToggleMenuItem(label string, action func(bool), iconName string, checked bool) *fyne.MenuItem {
	args := m.Called(label, action, iconName, checked)
	if args.Get(0) == nil {
		return nil
	}
	return args.Get(0).(*fyne.MenuItem)
}

func (m *MockPluginManager) OpenURL(u *url.URL) error {
	args := m.Called(u)
	return args.Error(0)
}

func (m *MockPluginManager) OpenPreferences(tab string) {
	m.Called(tab)
}

func (m *MockPluginManager) GetPreferences() fyne.Preferences {
	args := m.Called()
	if args.Get(0) == nil {
		return nil
	}
	return args.Get(0).(fyne.Preferences)
}

func (m *MockPluginManager) GetAssetManager() *asset.Manager {
	args := m.Called()
	if args.Get(0) == nil {
		return nil
	}
	return args.Get(0).(*asset.Manager)
}

func (m *MockPluginManager) RefreshTrayMenu() {
	for _, call := range m.ExpectedCalls {
		if call.Method == "RefreshTrayMenu" {
			m.Called()
			return
		}
	}
}

func (m *MockPluginManager) RebuildTrayMenu() {
	for _, call := range m.ExpectedCalls {
		if call.Method == "RebuildTrayMenu" {
			m.Called()
			return
		}
	}
}

func (m *MockPluginManager) RebuildTrayMenuImmediate() {
	for _, call := range m.ExpectedCalls {
		if call.Method == "RebuildTrayMenuImmediate" {
			m.Called()
			return
		}
	}
}

func (m *MockPluginManager) ShowTuneImagePopup(_ int, _ string, _ image.Rectangle, _ provider.TuningOptions, _ provider.TuningOptions, _ [9]string, _ [9]provider.CropAnchor, _ bool, _ func(provider.TuningOptions, func()), _ func()) {
}

func (m *MockPluginManager) ShowAskChilliPopup(spec ui.AskChilliPopupSpec) {
	m.Called(spec)
}

// mockTrayOS is a MockOS that also implements TrayCapableOS.
type mockTrayOS struct {
	*MockOS
	perScreen bool
	cursor    image.Point
	cursorOK  bool
}

func (m *mockTrayOS) HasPerScreenTray() bool                 { return m.perScreen }
func (m *mockTrayOS) GetCursorPosition() (image.Point, bool) { return m.cursor, m.cursorOK }

// MockOS is a mock implementation of the OS interface.
type MockOS struct {
	mock.Mock
}

func (m *MockOS) GetDesktopDimension() (int, int, error) {
	args := m.Called()
	return args.Int(0), args.Int(1), args.Error(2)
}

func (m *MockOS) SetWallpaper(path string, monitorID int) error {
	args := m.Called(path, monitorID)
	return args.Error(0)
}

func (m *MockOS) Stat(path string) (os.FileInfo, error) {
	args := m.Called(path)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(os.FileInfo), args.Error(1)
}

func (m *MockOS) GetMonitors() ([]Monitor, error) {
	args := m.Called()
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]Monitor), args.Error(1)
}

// MockImageStore is a mock implementation of the StoreInterface.
type MockImageStore struct {
	mock.Mock
}

func (m *MockImageStore) Count() int {
	args := m.Called()
	if len(args) == 0 {
		return 0
	}
	return args.Int(0)
}

func (m *MockImageStore) UsableCount() int {
	for _, call := range m.ExpectedCalls {
		if call.Method == "UsableCount" {
			args := m.Called()
			if len(args) == 0 {
				return 0
			}
			return args.Int(0)
		}
	}
	return 0
}

func (m *MockImageStore) Get(index int) (provider.Image, bool) {
	args := m.Called(index)
	return args.Get(0).(provider.Image), args.Bool(1)
}

func (m *MockImageStore) Remove(id string) (provider.Image, bool) {
	args := m.Called(id)
	return args.Get(0).(provider.Image), args.Bool(1)
}

func (m *MockImageStore) SetDerivativePath(id string, resKey string, path string) bool {
	// We don't use m.Called() here to prevent panicking in tests that don't explicitly
	// expect this method to be called, since it's an OS-specific internal detail.
	return true
}

func (m *MockImageStore) Exists(id string) bool {
	args := m.Called(id)
	return args.Bool(0)
}

func (m *MockImageStore) MarkSeen(filePath string) {
	m.Called(filePath)
}

func (m *MockImageStore) SeenCount() int {
	args := m.Called()
	if len(args) == 0 {
		return 0
	}
	return args.Int(0)
}

func (m *MockImageStore) GetIDsForResolution(resolution string) []string {
	args := m.Called(resolution)
	return args.Get(0).([]string)
}

func (m *MockImageStore) GetBucketSize(resolution string) int {
	args := m.Called(resolution)
	return args.Int(0)
}

func (m *MockImageStore) GetByID(id string) (provider.Image, bool) {
	for _, call := range m.ExpectedCalls {
		if call.Method == "GetByID" {
			args := m.Called(id)
			return args.Get(0).(provider.Image), args.Bool(1)
		}
	}
	return provider.Image{}, false
}

func (m *MockImageStore) SetFavorited(id string, favorited bool) bool {
	args := m.Called(id, favorited)
	return args.Bool(0)
}

func (m *MockImageStore) SetTuningOptions(id string, resKey string, opts provider.TuningOptions) bool {
	args := m.Called(id, resKey, opts)
	return args.Bool(0)
}

func (m *MockImageStore) ClearDerivatives(id string) bool {
	args := m.Called(id)
	return args.Bool(0)
}

func (m *MockImageStore) GetUpdateChannel() <-chan struct{} {
	args := m.Called()
	if args.Get(0) == nil {
		return nil
	}
	return args.Get(0).(<-chan struct{})
}

func (m *MockImageStore) Add(img provider.Image) bool {
	args := m.Called(img)
	return args.Bool(0)
}

func (m *MockImageStore) Clear() {
	m.Called()
}

func (m *MockImageStore) Sync(limit int, targetFlags map[string]bool, activeQueryIDs map[string]bool) {
	m.Called(limit, targetFlags, activeQueryIDs)
}

func (m *MockImageStore) GetKnownIDs() map[string]bool {
	args := m.Called()
	return args.Get(0).(map[string]bool)
}

func (m *MockImageStore) SetFileManager(fm *FileManager, cacheFile string) {
	m.Called(fm, cacheFile)
}

func (m *MockImageStore) SetAsyncSave(enabled bool) {
	m.Called(enabled)
}

func (m *MockImageStore) SetDebounceDuration(d time.Duration) {
	m.Called(d)
}

func (m *MockImageStore) SetQueryActiveFunc(fn func(string) bool) {
	m.Called(fn)
}

func (m *MockImageStore) LoadCache() error {
	args := m.Called()
	return args.Error(0)
}

func (m *MockImageStore) LoadAvoidSet(avoidSet map[string]bool) {
	m.Called(avoidSet)
}

func (m *MockImageStore) Wipe() {
	m.Called()
}

func (m *MockImageStore) RemoveByQueryID(queryID string) {
	m.Called(queryID)
}

func (m *MockImageStore) ResetFavorites() {
	m.Called()
}

func (m *MockImageStore) List() []provider.Image {
	args := m.Called()
	if args.Get(0) == nil {
		return nil
	}
	return args.Get(0).([]provider.Image)
}

func (m *MockImageStore) WaitForImages(ctx context.Context) error {
	args := m.Called(ctx)
	return args.Error(0)
}

// MockPipeline is a mock implementation of the JobSubmitter interface.
type MockPipeline struct {
	mock.Mock
}

func (m *MockPipeline) Submit(ctx context.Context, job DownloadJob) bool {
	args := m.Called(ctx, job)
	return args.Bool(0)
}

// MockImageProcessor is a mock implementation of the ImageProcessor interface.
type MockImageProcessor struct {
	mock.Mock
}

func (m *MockImageProcessor) DecodeImage(ctx context.Context, imgBytes []byte, contentType string) (image.Image, string, error) {
	args := m.Called(ctx, imgBytes, contentType)
	if args.Get(0) == nil {
		return nil, args.String(1), args.Error(2)
	}
	return args.Get(0).(image.Image), args.String(1), args.Error(2)
}

func (m *MockImageProcessor) EncodeImage(ctx context.Context, img image.Image, contentType string) ([]byte, error) {
	args := m.Called(ctx, img, contentType)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]byte), args.Error(1)
}

func (m *MockImageProcessor) FitImage(ctx context.Context, img image.Image, targetWidth, targetHeight int, opts provider.TuningOptions) (image.Image, error) {
	args := m.Called(ctx, img, targetWidth, targetHeight, opts)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(image.Image), args.Error(1)
}

func (m *MockImageProcessor) CheckCompatibility(imgWidth, imgHeight, targetWidth, targetHeight int) error {
	args := m.Called(imgWidth, imgHeight, targetWidth, targetHeight)
	return args.Error(0)
}

// MockImageProvider implements ImageProvider for testing
type MockImageProvider struct {
	mock.Mock
}

// MockThrottledProvider represents a provider with throttling capabilities (Circuit Breaker)
type MockThrottledProvider struct {
	MockImageProvider
}

func (m *MockThrottledProvider) IsThrottled() bool {
	args := m.Called()
	return args.Bool(0)
}

func (m *MockImageProvider) ID() string {
	args := m.Called()
	if len(args) == 0 {
		return "mock"
	}
	return args.String(0)
}

func (m *MockImageProvider) Name() string {
	args := m.Called()
	return args.String(0)
}

func (m *MockImageProvider) Type() provider.ProviderType {
	return provider.TypeCommunity
}

func (m *MockImageProvider) SupportsUserQueries() bool {
	args := m.Called()
	if len(args) == 0 {
		return true
	}
	return args.Bool(0)
}

func (m *MockImageProvider) ParseURL(webURL string) (string, error) {
	args := m.Called(webURL)
	return args.String(0), args.Error(1)
}

func (m *MockImageProvider) FetchImages(ctx context.Context, apiURL string, page int) ([]provider.Image, error) {
	args := m.Called(ctx, apiURL, page)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]provider.Image), args.Error(1)
}

func (m *MockImageProvider) EnrichImage(ctx context.Context, img provider.Image) (provider.Image, error) {
	args := m.Called(ctx, img)
	if args.Get(0) == nil {
		return provider.Image{}, args.Error(1)
	}
	return args.Get(0).(provider.Image), args.Error(1)
}

func (m *MockImageProvider) Title() string {
	args := m.Called()
	if len(args) == 0 {
		return "Mock"
	}
	return args.String(0)
}

func (m *MockImageProvider) HomeURL() string { return "https://mock.provider" }
func (m *MockImageProvider) CreateSettingsPanel(sm setting.SettingsManager) *schema.PanelSchema {
	return nil
}
func (m *MockImageProvider) CreateQueryPanel(sm setting.SettingsManager, pendingURL string) *schema.PanelSchema {
	return nil
}
func (m *MockImageProvider) GetAttributionType() provider.AttributionType {
	args := m.Called()
	if len(args) == 0 {
		return provider.AttributionBy
	}
	return args.Get(0).(provider.AttributionType)
}

func (m *MockImageProvider) GetProviderIcon() interface{} { return nil }

// StubImageProvider is a minimal cross-platform test double for provider.ImageProvider.
type StubImageProvider struct {
	icon interface{}
}

func (s *StubImageProvider) ID() string                             { return "stub" }
func (s *StubImageProvider) Name() string                           { return "Stub" }
func (s *StubImageProvider) HomeURL() string                        { return "" }
func (s *StubImageProvider) ParseURL(webURL string) (string, error) { return "", nil }
func (s *StubImageProvider) FetchImages(ctx context.Context, apiURL string, page int) ([]provider.Image, error) {
	return nil, nil
}
func (s *StubImageProvider) EnrichImage(ctx context.Context, img provider.Image) (provider.Image, error) {
	return img, nil
}
func (s *StubImageProvider) Title() string                { return "Stub" }
func (s *StubImageProvider) GetProviderIcon() interface{} { return s.icon }
func (s *StubImageProvider) CreateSettingsPanel(sm setting.SettingsManager) *schema.PanelSchema {
	return nil
}
func (s *StubImageProvider) Type() provider.ProviderType {
	return provider.TypeCommunity
}
func (s *StubImageProvider) SupportsUserQueries() bool {
	return true
}
func (s *StubImageProvider) CreateQueryPanel(sm setting.SettingsManager, pendingURL string) *schema.PanelSchema {
	return nil
}
func (s *StubImageProvider) GetAttributionType() provider.AttributionType {
	return provider.AttributionBy
}

type dynamicMonitorStubOS struct {
	monitors []Monitor
}

func (d *dynamicMonitorStubOS) GetDesktopDimension() (int, int, error) {
	if len(d.monitors) > 0 {
		return d.monitors[0].Rect.Dx(), d.monitors[0].Rect.Dy(), nil
	}
	return 1920, 1080, nil
}
func (d *dynamicMonitorStubOS) GetMonitors() ([]Monitor, error)    { return d.monitors, nil }
func (d *dynamicMonitorStubOS) SetWallpaper(_ string, _ int) error { return nil }
func (d *dynamicMonitorStubOS) Stat(p string) (os.FileInfo, error) { return os.Stat(p) }

func makeTestJPEGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 90, B: 140, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}))
	return buf.Bytes()
}
