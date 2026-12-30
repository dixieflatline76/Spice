package askchilli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type errWalkFS struct{}

func (errWalkFS) Open(string) (fs.File, error) { return nil, errors.New("open boom") }

type errReadFileFS struct {
	base fstest.MapFS
}

func (e errReadFileFS) Open(name string) (fs.File, error) {
	if name == "." {
		return e.base.Open(name)
	}
	return nil, errors.New("read file boom")
}

type fakeBadDirEntry struct {
	name    string
	infoErr error
}

func (d fakeBadDirEntry) Name() string               { return d.name }
func (d fakeBadDirEntry) IsDir() bool                { return false }
func (d fakeBadDirEntry) Type() fs.FileMode          { return 0 }
func (d fakeBadDirEntry) Info() (fs.FileInfo, error) { return nil, d.infoErr }

type fakeRootDirFile struct {
	entries []fs.DirEntry
	read    bool
}

func (f *fakeRootDirFile) Stat() (fs.FileInfo, error) { return fakeDirInfo{}, nil }
func (f *fakeRootDirFile) Read([]byte) (int, error)   { return 0, errors.New("is dir") }
func (f *fakeRootDirFile) Close() error               { return nil }
func (f *fakeRootDirFile) ReadDir(int) ([]fs.DirEntry, error) {
	if f.read {
		return nil, nil
	}
	f.read = true
	return f.entries, nil
}

type fakeDirInfo struct{}

func (fakeDirInfo) Name() string       { return "." }
func (fakeDirInfo) Size() int64        { return 0 }
func (fakeDirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0755 }
func (fakeDirInfo) ModTime() time.Time { return time.Time{} }
func (fakeDirInfo) IsDir() bool        { return true }
func (fakeDirInfo) Sys() any           { return nil }

type singleDirFS struct {
	entries []fs.DirEntry
}

func (s singleDirFS) Open(name string) (fs.File, error) {
	if name == "." {
		return &fakeRootDirFile{entries: s.entries}, nil
	}
	return nil, errors.New("unexpected open")
}

func TestStageEmbeddedModel(t *testing.T) {
	mockFS := fstest.MapFS{
		"config.json":               {Data: []byte(`{"architectures":["BertModel"]}`)},
		"tokenizer.json":            {Data: []byte(`{"version":"1.0"}`)},
		"onnx/model_quantized.onnx": {Data: []byte("fake-onnx-bytes-0123456789")},
	}

	t.Run("validates arguments and empty fs", func(t *testing.T) {
		_, err := StageEmbeddedModel("", mockFS)
		assert.Error(t, err)

		_, err = StageEmbeddedModel(t.TempDir(), nil)
		assert.Error(t, err)

		_, err = StageEmbeddedModel(t.TempDir(), fstest.MapFS{})
		assert.Error(t, err)
	})

	t.Run("fresh stage, idempotent cache hit, and self-healing on corruption", func(t *testing.T) {
		cacheRoot := t.TempDir()

		dir1, err := StageEmbeddedModel(cacheRoot, mockFS)
		require.NoError(t, err)
		assert.DirExists(t, dir1)

		onnxPath := filepath.Join(dir1, "onnx", "model_quantized.onnx")
		origBytes, err := os.ReadFile(onnxPath)
		require.NoError(t, err)
		assert.Equal(t, []byte("fake-onnx-bytes-0123456789"), origBytes)

		// Second call is an intact cache hit and returns the identical directory.
		dir2, err := StageEmbeddedModel(cacheRoot, mockFS)
		require.NoError(t, err)
		assert.Equal(t, dir1, dir2)

		// Corrupting the ONNX file size triggers automatic self-healing re-extraction.
		require.NoError(t, os.WriteFile(onnxPath, []byte("short"), 0600))
		dir3, err := StageEmbeddedModel(cacheRoot, mockFS)
		require.NoError(t, err)
		assert.Equal(t, dir1, dir3)

		healed, err := os.ReadFile(onnxPath)
		require.NoError(t, err)
		assert.Equal(t, []byte("fake-onnx-bytes-0123456789"), healed)
	})

	t.Run("returns error when cacheRoot points to an existing regular file", func(t *testing.T) {
		blockingFile := filepath.Join(t.TempDir(), "not-a-dir")
		require.NoError(t, os.WriteFile(blockingFile, []byte("block"), 0600))

		_, err := StageEmbeddedModel(blockingFile, mockFS)
		assert.Error(t, err)
	})

	t.Run("covers fs read, atomic write, and subdir extraction failures", func(t *testing.T) {
		_, err := StageEmbeddedModel(t.TempDir(), errWalkFS{})
		assert.Error(t, err)

		// writeAtomicBytes error on non-existent parent dir and rename onto directory
		assert.Error(t, writeAtomicBytes(filepath.Join(t.TempDir(), "missing", "f.bin"), []byte("x")))
		dirTarget := filepath.Join(t.TempDir(), "dir_target")
		require.NoError(t, os.MkdirAll(dirTarget, 0700))
		assert.Error(t, writeAtomicBytes(dirTarget, []byte("x")))

		// extractFileAtomic missing file in FS, blocked parent path, and atomic-write-onto-directory failure
		assert.Error(t, extractFileAtomic(mockFS, "does-not-exist.bin", t.TempDir()))
		fileBlock := filepath.Join(t.TempDir(), "onnx")
		require.NoError(t, os.WriteFile(fileBlock, []byte("x"), 0600))
		assert.Error(t, extractFileAtomic(mockFS, "onnx/model_quantized.onnx", filepath.Dir(fileBlock)))
		dirCollisionRoot := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(dirCollisionRoot, "config.json"), 0700))
		assert.Error(t, extractFileAtomic(mockFS, "config.json", dirCollisionRoot))
		_, _, err = collectManifest(errReadFileFS{base: mockFS})
		assert.Error(t, err)
		_, _, err = collectManifest(singleDirFS{entries: []fs.DirEntry{fakeBadDirEntry{name: ".."}}})
		assert.Error(t, err)
		_, _, err = collectManifest(singleDirFS{entries: []fs.DirEntry{fakeBadDirEntry{name: "bad.bin", infoErr: errors.New("stat boom")}}})
		assert.Error(t, err)
	})
}
