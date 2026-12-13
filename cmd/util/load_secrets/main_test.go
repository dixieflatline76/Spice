package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyMapValidity(t *testing.T) {
	goModPath := filepath.Join("..", "..", "..", "go.mod")
	modPath := readModulePath(goModPath)
	assert.Equal(t, "github.com/dixieflatline76/Spice/v3", modPath)

	keyMap := buildKeyMap(modPath)
	modulePrefix := modPath + "/"

	for envKey, fullPath := range keyMap {
		t.Run(envKey, func(t *testing.T) {
			if !strings.HasPrefix(fullPath, modulePrefix) {
				t.Fatalf("Path %s does not start with module prefix %s", fullPath, modulePrefix)
			}

			relWithVar := strings.TrimPrefix(fullPath, modulePrefix)
			lastDot := strings.LastIndex(relWithVar, ".")
			if lastDot == -1 {
				t.Fatalf("Invalid path format: %s (missing dot)", fullPath)
			}

			relDir := relWithVar[:lastDot]
			varName := relWithVar[lastDot+1:]

			absDir, err := filepath.Abs(filepath.Join("..", "..", "..", relDir))
			if err != nil {
				t.Fatalf("Failed to resolve directory: %v", err)
			}

			if _, err := os.Stat(absDir); os.IsNotExist(err) {
				t.Fatalf("Directory does not exist: %s", absDir)
			}

			fset := token.NewFileSet()
			entries, err := os.ReadDir(absDir)
			if err != nil {
				t.Fatalf("Failed to read directory %s: %v", absDir, err)
			}

			found := false
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
					continue
				}
				file, err := parser.ParseFile(fset, filepath.Join(absDir, entry.Name()), nil, 0)
				if err != nil {
					t.Fatalf("Failed to parse file %s: %v", entry.Name(), err)
				}
				for _, decl := range file.Decls {
					genDecl, ok := decl.(*ast.GenDecl)
					if !ok || genDecl.Tok != token.VAR {
						continue
					}
					for _, spec := range genDecl.Specs {
						valueSpec, ok := spec.(*ast.ValueSpec)
						if !ok {
							continue
						}
						for _, id := range valueSpec.Names {
							if id.Name == varName {
								found = true
								break
							}
						}
						if found {
							break
						}
					}
					if found {
						break
					}
				}
				if found {
					break
				}
			}

			if !found {
				t.Errorf("Variable %s NOT FOUND in package %s (path: %s). Regression detected!", varName, relDir, fullPath)
			} else {
				fmt.Printf("✓ Validated mapping: %s -> %s\n", envKey, fullPath)
			}
		})
	}
}

func TestLoadSecrets_LayeredPrecedenceAndFallbacks(t *testing.T) {
	tmp := t.TempDir()

	// Fallback when go.mod does not exist or has no module line
	assert.Equal(t, defaultModulePath, readModulePath(filepath.Join(tmp, "missing.mod")))
	emptyMod := filepath.Join(tmp, "empty.mod")
	require.NoError(t, os.WriteFile(emptyMod, []byte("go 1.25\n"), 0o600))
	assert.Equal(t, defaultModulePath, readModulePath(emptyMod))

	commentMod := filepath.Join(tmp, "comment.mod")
	require.NoError(t, os.WriteFile(commentMod, []byte("module github.com/dixieflatline76/Spice/v3 // v3\n"), 0o600))
	assert.Equal(t, "github.com/dixieflatline76/Spice/v3", readModulePath(commentMod))

	assert.Equal(t, buildKeyMap(defaultModulePath), buildKeyMap(""))
	assert.Len(t, defaultSecretFiles(tmp), 3)
	assert.Len(t, defaultSecretFiles(""), 1)

	// Layer 1: ~/.spice-secrets/store.env
	homeVault := filepath.Join(tmp, "store.env")
	require.NoError(t, os.WriteFile(homeVault, []byte(`
# Home vault
export GOOGLE_PHOTOS_CLIENT_ID="home-client-id"
GOOGLE_PHOTOS_CLIENT_SECRET='home-secret'
MALFORMED_LINE
`), 0o600))

	// Layer 2: repo .spice_secrets overrides client ID only
	repoVault := filepath.Join(tmp, ".spice_secrets")
	require.NoError(t, os.WriteFile(repoVault, []byte("GOOGLE_PHOTOS_CLIENT_ID=repo-client-id\n"), 0o600))

	keyMap := buildKeyMap("github.com/dixieflatline76/Spice/v3")

	// Without env override: repo overrides ID, home vault supplies secret
	got := buildLDFlags(keyMap, []string{homeVault, repoVault, filepath.Join(tmp, "nonexistent")}, func(string) string { return "" })
	assert.Contains(t, got, "-X github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/googlephotos.GoogleClientID=repo-client-id")
	assert.Contains(t, got, "-X github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/googlephotos.GoogleClientSecret=home-secret")

	// Layer 3: explicit env var overrides file layers
	gotEnv := buildLDFlags(keyMap, []string{homeVault, repoVault}, func(k string) string {
		if k == "GOOGLE_PHOTOS_CLIENT_SECRET" {
			return "ci-env-secret"
		}
		return ""
	})
	assert.Contains(t, gotEnv, "GoogleClientSecret=ci-env-secret")

	// Empty when no secrets exist anywhere
	assert.Empty(t, buildLDFlags(keyMap, []string{filepath.Join(tmp, "none")}, nil))
}
