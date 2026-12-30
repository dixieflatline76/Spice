package askchilli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	stagedMarkerFile  = ".staged.sha256"
	modelOnnxRelPath  = "onnx/model_quantized.onnx"
	modelSubdirPrefix = "askchilli-"
)

type stagedFileEntry struct {
	relPath string
	size    int64
}

// StageEmbeddedModel materializes all files from modelFS into a versioned, content-hashed
// subdirectory under filepath.Join(cacheRoot, "models"). If the target directory is already
// intact with the matching manifest digest, StageEmbeddedModel returns immediately without
// rewriting disk files.
func StageEmbeddedModel(cacheRoot string, modelFS fs.FS) (string, error) {
	if strings.TrimSpace(cacheRoot) == "" {
		return "", errors.New("cacheRoot must not be empty")
	}
	if modelFS == nil {
		return "", errors.New("modelFS must not be nil")
	}

	entries, digest, err := collectManifest(modelFS)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "", errors.New("modelFS contains no files")
	}

	targetDir := filepath.Join(cacheRoot, "models", modelSubdirPrefix+digest[:12])
	if isStagingIntact(targetDir, digest, entries) {
		return targetDir, nil
	}

	if err := os.MkdirAll(targetDir, 0700); err != nil {
		return "", fmt.Errorf("create model cache dir: %w", err)
	}

	for _, entry := range entries {
		if err := extractFileAtomic(modelFS, entry.relPath, targetDir); err != nil {
			return "", err
		}
	}

	markerPath := filepath.Join(targetDir, stagedMarkerFile)
	if err := writeAtomicBytes(markerPath, []byte(digest)); err != nil {
		return "", fmt.Errorf("write model staging marker: %w", err)
	}

	return targetDir, nil
}

func collectManifest(modelFS fs.FS) ([]stagedFileEntry, string, error) {
	var entries []stagedFileEntry
	err := fs.WalkDir(modelFS, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !fs.ValidPath(p) {
			return fmt.Errorf("invalid embedded path %q", p)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entries = append(entries, stagedFileEntry{relPath: p, size: info.Size()})
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("scan embedded model: %w", err)
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].relPath < entries[j].relPath })

	h := sha256.New()
	for _, entry := range entries {
		_, _ = fmt.Fprintf(h, "%s:%d\n", entry.relPath, entry.size)
		data, err := fs.ReadFile(modelFS, entry.relPath)
		if err != nil {
			return nil, "", fmt.Errorf("read embedded %s: %w", entry.relPath, err)
		}
		_, _ = h.Write(data)
	}

	return entries, hex.EncodeToString(h.Sum(nil)), nil
}

func isStagingIntact(targetDir, expectedDigest string, entries []stagedFileEntry) bool {
	markerBytes, err := os.ReadFile(filepath.Join(targetDir, stagedMarkerFile)) //nolint:gosec // G304: bounded to cacheRoot/models/askchilli-<hash>
	if err != nil || strings.TrimSpace(string(markerBytes)) != expectedDigest {
		return false
	}
	for _, entry := range entries {
		destPath := filepath.Join(targetDir, filepath.FromSlash(entry.relPath))
		info, statErr := os.Stat(destPath)
		if statErr != nil || info.IsDir() || info.Size() != entry.size {
			return false
		}
	}
	return true
}

func extractFileAtomic(modelFS fs.FS, relPath, targetDir string) error {
	destPath := filepath.Join(targetDir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(destPath), 0700); err != nil {
		return fmt.Errorf("mkdir for %s: %w", relPath, err)
	}

	data, err := fs.ReadFile(modelFS, relPath)
	if err != nil {
		return fmt.Errorf("read embedded %s: %w", relPath, err)
	}
	if err := writeAtomicBytes(destPath, data); err != nil {
		return fmt.Errorf("stage %s: %w", relPath, err)
	}
	return nil
}

func writeAtomicBytes(destPath string, data []byte) error {
	tmpPath := destPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
