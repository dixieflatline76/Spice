package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const defaultModulePath = "github.com/dixieflatline76/Spice/v3"

func buildKeyMap(modulePath string) map[string]string {
	modulePath = strings.TrimRight(strings.TrimSpace(modulePath), "/")
	if modulePath == "" {
		modulePath = defaultModulePath
	}
	return map[string]string{
		"GOOGLE_PHOTOS_CLIENT_ID":     modulePath + "/pkg/wallpaper/providers/googlephotos.GoogleClientID",
		"GOOGLE_PHOTOS_CLIENT_SECRET": modulePath + "/pkg/wallpaper/providers/googlephotos.GoogleClientSecret",
	}
}

func readModulePath(goModPath string) string {
	data, err := os.ReadFile(goModPath) //nolint:gosec // Local build tool reading go.mod
	if err != nil {
		return defaultModulePath
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if after, ok := strings.CutPrefix(line, "module "); ok {
			mod := strings.TrimSpace(after)
			if idx := strings.Index(mod, "//"); idx >= 0 {
				mod = strings.TrimSpace(mod[:idx])
			}
			if mod != "" {
				return mod
			}
		}
	}
	return defaultModulePath
}

func defaultSecretFiles(homeDir string) []string {
	var files []string
	if strings.TrimSpace(homeDir) != "" {
		files = append(files,
			filepath.Join(homeDir, ".spice-secrets", "store.env"),
			filepath.Join(homeDir, ".spice-secrets", ".spice_secrets"),
		)
	}
	files = append(files, ".spice_secrets")
	return files
}

func loadSecretsFromFile(path string, keyMap, collected map[string]string) {
	file, err := os.Open(path) //nolint:gosec // Local developer secret file path
	if err != nil {
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := trimValue(parts[1])
		if pkgPath, ok := keyMap[key]; ok && val != "" {
			collected[pkgPath] = val
		}
	}
	_ = scanner.Err()
}

func buildLDFlags(keyMap map[string]string, secretFiles []string, getenv func(string) string) string {
	collected := make(map[string]string, len(keyMap))

	// 1. Machine-wide (~/.spice-secrets/store.env) then repo-local (.spice_secrets) files
	for _, f := range secretFiles {
		loadSecretsFromFile(f, keyMap, collected)
	}

	// 2. Explicit environment variables override files (CI or one-off command overrides)
	if getenv != nil {
		for key, pkgPath := range keyMap {
			if val := trimValue(getenv(key)); val != "" {
				collected[pkgPath] = val
			}
		}
	}

	if len(collected) == 0 {
		return ""
	}

	paths := make([]string, 0, len(collected))
	for pkgPath := range collected {
		paths = append(paths, pkgPath)
	}
	sort.Strings(paths)

	ldflags := make([]string, 0, len(paths))
	for _, pkgPath := range paths {
		ldflags = append(ldflags, fmt.Sprintf("-X %s=%s", pkgPath, collected[pkgPath]))
	}
	return strings.Join(ldflags, " ")
}

func main() {
	homeDir, _ := os.UserHomeDir()
	keyMap := buildKeyMap(readModulePath("go.mod"))
	out := buildLDFlags(keyMap, defaultSecretFiles(homeDir), os.Getenv)
	if out != "" {
		fmt.Print(out)
	}
}

func trimValue(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = s[1 : len(s)-1]
	}
	return s
}
