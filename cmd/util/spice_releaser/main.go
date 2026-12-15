package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/google/go-github/v63/github"
)

const (
	repoOwner   = "dixieflatline76"
	repoName    = "Spice"
	homebrewTap = "homebrew-spice"
)

const homebrewCaskTmpl = `cask "spice" do
  arch arm: "arm64", intel: "x86_64"

  version "{{.Version}}"
  sha256 "{{.DMGHash}}"

  url "https://github.com/dixieflatline76/Spice/releases/download/v#{version}/Spice-Lite-#{version}-macos-#{arch}.dmg"
  name "Spice Lite"
  desc "Highly-concurrent, plugin-driven desktop environment engine"
  homepage "https://spicebox.dev"

  auto_updates true

  app "Spice Lite.app"
  app "Spice Wallpaper Manager Extension.app"

  zap trash: [
    "~/Library/Application Support/Spice",
    "~/Library/Preferences/com.dixieflatline76.spice.plist",
    "~/Library/Saved Application State/com.dixieflatline76.spice.savedState",
  ]
end
`

type releaseArtifact struct {
	Path     string
	BaseName string
}

// expectedReleaseArtifacts returns the public GitHub Release assets for Spice v3+:
// the signed/notarized macOS Spice Lite DMG and the browser extensions.
// Windows Full Edition ships exclusively via the Microsoft Store (9NPBQ3C91WPF).
func expectedReleaseArtifacts(version string) []releaseArtifact {
	paths := []string{
		fmt.Sprintf("dist/Spice-Lite-%s-macos-arm64.dmg", version),
		fmt.Sprintf("dist/Spice-Extension-%s-chrome.zip", version),
		fmt.Sprintf("dist/Spice-Extension-%s-firefox.zip", version),
	}
	out := make([]releaseArtifact, len(paths))
	for i, p := range paths {
		out[i] = releaseArtifact{
			Path:     p,
			BaseName: filepath.Base(p),
		}
	}
	return out
}

func renderTemplate(tmpl string, data interface{}) (string, error) {
	t, err := template.New("tmpl").Parse(tmpl)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func hashAndWriteChecksums(artifacts []releaseArtifact, checksumPath string) (map[string]string, error) {
	hashes := make(map[string]string, len(artifacts))
	var checksumData bytes.Buffer

	for _, a := range artifacts {
		if _, err := os.Stat(a.Path); os.IsNotExist(err) {
			return nil, fmt.Errorf("required artifact missing: %s", a.Path)
		}
		hash, err := hashFile(a.Path)
		if err != nil {
			return nil, fmt.Errorf("failed to hash %s: %w", a.Path, err)
		}
		hashes[a.BaseName] = hash
		checksumData.WriteString(fmt.Sprintf("%s  %s\n", hash, a.BaseName))
		log.Printf("Hashed %s -> %s", a.BaseName, hash)
	}

	if err := os.WriteFile(checksumPath, checksumData.Bytes(), 0o600); err != nil {
		return nil, fmt.Errorf("failed to write %s: %w", checksumPath, err)
	}
	return hashes, nil
}

func main() {
	log.SetFlags(log.Lshortfile | log.Ltime)

	token := os.Getenv("SPICE_RELEASER_TOKEN")
	if token == "" {
		log.Fatal("SPICE_RELEASER_TOKEN environment variable is not set")
	}

	tag := os.Getenv("GITHUB_REF_NAME")
	if tag == "" {
		log.Fatal("GITHUB_REF_NAME environment variable is not set")
	}
	if !strings.HasPrefix(tag, "v") {
		log.Fatalf("Tag %s does not start with 'v'", tag)
	}

	version := strings.TrimPrefix(tag, "v")
	log.Printf("Starting release process for version: %s (tag: %s)", version, tag)

	client := github.NewClient(nil).WithAuthToken(token)
	ctx := context.Background()

	// 1. Artifact Verification & Hashing
	artifacts := expectedReleaseArtifacts(version)
	hashes, err := hashAndWriteChecksums(artifacts, "checksums.txt")
	if err != nil {
		log.Fatal(err)
	}
	log.Println("Successfully generated checksums.txt")

	dmgHash := hashes[fmt.Sprintf("Spice-Lite-%s-macos-arm64.dmg", version)]

	// 2. GitHub Release Management
	release, resp, err := client.Repositories.GetReleaseByTag(ctx, repoOwner, repoName, tag)
	if err != nil && resp != nil && resp.StatusCode == 404 {
		log.Println("Release not found, creating a new release...")
		newRelease := &github.RepositoryRelease{
			TagName: github.String(tag),
			Name:    github.String("Spice " + tag),
			Body:    github.String("Automated release for " + tag),
			Draft:   github.Bool(false),
		}
		release, _, err = client.Repositories.CreateRelease(ctx, repoOwner, repoName, newRelease)
		if err != nil {
			log.Fatalf("Failed to create release: %v", err)
		}
	} else if err != nil {
		log.Fatalf("Failed to fetch release: %v", err)
	}

	// Upload artifacts + checksums
	uploadFiles := []string{"checksums.txt"}
	for _, a := range artifacts {
		uploadFiles = append(uploadFiles, a.Path)
	}

	for _, file := range uploadFiles {
		uploadAsset(ctx, client, release.GetID(), file)
	}

	// Check if we should skip package manager distribution (prerelease builds)
	if strings.EqualFold(os.Getenv("SKIP_DISTRIBUTION"), "true") {
		log.Println("SKIP_DISTRIBUTION=true — skipping Homebrew Cask update. Assets uploaded successfully!")
		return
	}

	// 3. Homebrew Cask Automation (macOS Spice Lite DMG)
	updateRepoFile(ctx, client, homebrewTap, "Casks/spice.rb", homebrewCaskTmpl, struct {
		Version string
		DMGHash string
	}{version, dmgHash}, fmt.Sprintf("Bump spice to %s", version))

	log.Println("Release process completed successfully!")
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path) //nolint:gosec // Controlled release artifact path
	if err != nil {
		return "", err
	}
	defer file.Close()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func uploadAsset(ctx context.Context, client *github.Client, releaseID int64, path string) {
	file, err := os.Open(path) //nolint:gosec // Controlled release artifact path
	if err != nil {
		log.Fatalf("Failed to open %s for upload: %v", path, err)
	}
	defer file.Close()

	baseName := filepath.Base(path)

	assets, _, err := client.Repositories.ListReleaseAssets(ctx, repoOwner, repoName, releaseID, nil)
	if err != nil {
		log.Fatalf("Failed to list assets: %v", err)
	}
	for _, asset := range assets {
		if asset.GetName() == baseName {
			log.Printf("Asset %s already exists, deleting...", baseName)
			_, err = client.Repositories.DeleteReleaseAsset(ctx, repoOwner, repoName, asset.GetID())
			if err != nil {
				log.Fatalf("Failed to delete existing asset %s: %v", baseName, err)
			}
		}
	}

	opts := &github.UploadOptions{Name: baseName}
	log.Printf("Uploading %s...", baseName)
	_, _, err = client.Repositories.UploadReleaseAsset(ctx, repoOwner, repoName, releaseID, opts, file)
	if err != nil {
		log.Fatalf("Failed to upload %s: %v", baseName, err)
	}
	log.Printf("Successfully uploaded %s", baseName)
}

// updateRepoFile commits a single rendered template to a repo using the Contents API.
// Used for Homebrew cask updates where a single-file commit is appropriate.
func updateRepoFile(ctx context.Context, client *github.Client, repo, path, tmpl string, data interface{}, commitMsg string) {
	content, err := renderTemplate(tmpl, data)
	if err != nil {
		log.Fatalf("Failed to render template for %s: %v", path, err)
	}

	var sha *string
	fileContent, _, resp, err := client.Repositories.GetContents(ctx, repoOwner, repo, path, nil)
	if err != nil {
		if resp != nil && resp.StatusCode == 404 {
			log.Printf("File %s does not exist in %s, will create.", path, repo)
		} else {
			log.Fatalf("Failed to get contents of %s in %s: %v", path, repo, err)
		}
	} else {
		decoded, _ := fileContent.GetContent()
		if decoded == content {
			log.Printf("File %s is already up to date.", path)
			return
		}
		sha = fileContent.SHA
	}

	opts := &github.RepositoryContentFileOptions{
		Message: github.String(commitMsg),
		Content: []byte(content),
		SHA:     sha,
	}

	log.Printf("Committing %s to %s...", path, repo)
	var createErr error
	if sha == nil {
		_, _, createErr = client.Repositories.CreateFile(ctx, repoOwner, repo, path, opts)
	} else {
		_, _, createErr = client.Repositories.UpdateFile(ctx, repoOwner, repo, path, opts)
	}

	if createErr != nil {
		log.Fatalf("Failed to commit %s: %v", path, createErr)
	}
	log.Printf("Successfully committed %s to %s", path, repo)
}
