package hostupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxReleaseMetadataBytes = 1 << 20

type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}

type githubRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

func FetchRelease(ctx context.Context, client HTTPDoer, feedURL, version string) (Release, error) {
	if client == nil {
		client = http.DefaultClient
	}
	feedURL = strings.TrimRight(strings.TrimSpace(feedURL), "/")
	if feedURL == "" {
		feedURL = DefaultFeedURL
	}
	requestURL := feedURL + "/latest"
	if NormalizeVersion(version) != "" {
		requestURL = feedURL + "/tags/v" + NormalizeVersion(version)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "epsgen-updater")
	resp, err := client.Do(req)
	if err != nil {
		return Release{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return Release{}, fmt.Errorf("release feed returned %s", resp.Status)
	}
	var raw githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReleaseMetadataBytes)).Decode(&raw); err != nil {
		return Release{}, fmt.Errorf("decode release: %w", err)
	}
	if raw.Draft || raw.Prerelease {
		return Release{}, fmt.Errorf("release %q is not stable", raw.TagName)
	}
	result := Release{
		Version:     NormalizeVersion(raw.TagName),
		Title:       raw.Name,
		Notes:       raw.Body,
		PageURL:     raw.HTMLURL,
		PublishedAt: raw.PublishedAt,
	}
	if _, err := CompareVersions(result.Version, "0.0.0"); err != nil {
		return Release{}, err
	}
	for _, asset := range raw.Assets {
		switch {
		case asset.Name == "epsgen_"+result.Version+"_amd64.deb":
			result.PackageURL = asset.BrowserDownloadURL
		case asset.Name == "epsgen_"+result.Version+".manifest.json":
			result.ManifestURL = asset.BrowserDownloadURL
		case asset.Name == "epsgen_"+result.Version+".manifest.json.sig":
			result.SignatureURL = asset.BrowserDownloadURL
		}
	}
	return result, nil
}

func DownloadAndVerify(ctx context.Context, client HTTPDoer, release Release, publicKeyHex, destination string) (Manifest, error) {
	if err := validateReleaseURLs(release); err != nil {
		return Manifest{}, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(publicKeyHex))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return Manifest{}, fmt.Errorf("EPSGEN_RELEASE_PUBLIC_KEY must contain a 32-byte Ed25519 public key in hex")
	}
	if err := os.MkdirAll(destination, 0700); err != nil {
		return Manifest{}, err
	}
	manifestBytes, err := downloadBytes(ctx, client, release.ManifestURL, maxReleaseMetadataBytes)
	if err != nil {
		return Manifest{}, fmt.Errorf("download manifest: %w", err)
	}
	signature, err := downloadBytes(ctx, client, release.SignatureURL, maxReleaseMetadataBytes)
	if err != nil {
		return Manifest{}, fmt.Errorf("download signature: %w", err)
	}
	decodedSignature := make([]byte, ed25519.SignatureSize)
	decoded, err := hex.Decode(decodedSignature, []byte(strings.TrimSpace(string(signature))))
	if err != nil || decoded != ed25519.SignatureSize {
		return Manifest{}, fmt.Errorf("invalid manifest signature encoding")
	}
	if !ed25519.Verify(ed25519.PublicKey(key), manifestBytes, decodedSignature) {
		return Manifest{}, fmt.Errorf("manifest signature verification failed")
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode manifest: %w", err)
	}
	if NormalizeVersion(manifest.Version) != NormalizeVersion(release.Version) {
		return Manifest{}, fmt.Errorf("manifest version %q does not match release %q", manifest.Version, release.Version)
	}
	if filepath.Base(manifest.Package) != manifest.Package || manifest.Package != "epsgen_"+NormalizeVersion(release.Version)+"_amd64.deb" {
		return Manifest{}, fmt.Errorf("unexpected package name %q", manifest.Package)
	}
	expectedHash, err := hex.DecodeString(manifest.SHA256)
	if err != nil || len(expectedHash) != sha256.Size {
		return Manifest{}, fmt.Errorf("manifest contains an invalid SHA-256")
	}
	packagePath := filepath.Join(destination, manifest.Package)
	if err := downloadFile(ctx, client, release.PackageURL, packagePath); err != nil {
		return Manifest{}, err
	}
	if err := verifyPackage(packagePath, manifest.Size, expectedHash); err != nil {
		_ = os.Remove(packagePath)
		return Manifest{}, err
	}
	return manifest, nil
}

func VerifyLocalPackage(manifestPath, signaturePath, publicKeyHex, packagePath string) (Manifest, error) {
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		return Manifest{}, err
	}
	signatureBytes, err := os.ReadFile(signaturePath)
	if err != nil {
		return Manifest{}, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(publicKeyHex))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return Manifest{}, fmt.Errorf("invalid Ed25519 public key")
	}
	signature, err := hex.DecodeString(strings.TrimSpace(string(signatureBytes)))
	if err != nil || len(signature) != ed25519.SignatureSize {
		return Manifest{}, fmt.Errorf("invalid manifest signature")
	}
	if !ed25519.Verify(ed25519.PublicKey(key), manifestBytes, signature) {
		return Manifest{}, fmt.Errorf("manifest signature verification failed")
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return Manifest{}, err
	}
	expectedHash, err := hex.DecodeString(manifest.SHA256)
	if err != nil || len(expectedHash) != sha256.Size {
		return Manifest{}, fmt.Errorf("invalid package SHA-256")
	}
	if err := verifyPackage(packagePath, manifest.Size, expectedHash); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func verifyPackage(path string, expectedSize int64, expectedHash []byte) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return err
	}
	if expectedSize > 0 && size != expectedSize {
		return fmt.Errorf("package size mismatch: got %d, expected %d", size, expectedSize)
	}
	if !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), hex.EncodeToString(expectedHash)) {
		return fmt.Errorf("package SHA-256 mismatch")
	}
	return nil
}

func validateReleaseURLs(release Release) error {
	for _, raw := range []string{release.PackageURL, release.ManifestURL, release.SignatureURL} {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" {
			return fmt.Errorf("invalid release asset URL")
		}
		if parsed.Scheme != "https" && !(parsed.Scheme == "http" && os.Getenv("EPSGEN_UPDATE_ALLOW_HTTP") == "1") {
			return fmt.Errorf("release assets must use HTTPS")
		}
	}
	return nil
}

func downloadBytes(ctx context.Context, client HTTPDoer, rawURL string, limit int64) ([]byte, error) {
	resp, err := download(ctx, client, rawURL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("release metadata exceeds %d bytes", limit)
	}
	return data, nil
}

func downloadFile(ctx context.Context, client HTTPDoer, rawURL, destination string) error {
	resp, err := download(ctx, client, rawURL)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	partial := destination + ".partial"
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, resp.Body)
	closeErr := file.Close()
	if copyErr != nil {
		_ = os.Remove(partial)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(partial)
		return closeErr
	}
	return os.Rename(partial, destination)
}

func download(ctx context.Context, client HTTPDoer, rawURL string) (*http.Response, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "epsgen-updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.Request != nil && resp.Request.URL != nil {
		scheme := resp.Request.URL.Scheme
		if scheme != "https" && !(scheme == "http" && os.Getenv("EPSGEN_UPDATE_ALLOW_HTTP") == "1") {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("release asset redirect changed the allowed transport")
		}
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("download returned %s", resp.Status)
	}
	return resp, nil
}
