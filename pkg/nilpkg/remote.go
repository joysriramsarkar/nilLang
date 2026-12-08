package nilpkg

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RemoteRegistry is a read-only client for the Onuron package API. It fetches
// one package's metadata so `nil lock` can pin a published version without an
// install step.
type RemoteRegistry struct {
	BaseURL string
	Client  *http.Client
}

func NewRemoteRegistry(baseURL string) *RemoteRegistry {
	return &RemoteRegistry{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Client:  &http.Client{Timeout: 10 * time.Second},
	}
}

// Lookup fetches the registry's current record for one package.
func (r *RemoteRegistry) Lookup(name string) (*InstalledPackage, error) {
	if r == nil || r.BaseURL == "" {
		return nil, fmt.Errorf("remote registry URL is empty")
	}
	endpoint := r.BaseURL + "/api/v1/packages/" + url.PathEscape(name)
	resp, err := r.client().Get(endpoint)
	if err != nil {
		return nil, fmt.Errorf("registry lookup %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("registry lookup %s: HTTP %d: %s", name, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var pkg struct {
		Name         string            `json:"name"`
		Version      string            `json:"version"`
		Description  string            `json:"description"`
		Author       string            `json:"author"`
		Checksum     string            `json:"checksum"`
		DownloadURL  string            `json:"download_url"`
		Size         int64             `json:"size_bytes"`
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&pkg); err != nil {
		return nil, fmt.Errorf("registry lookup %s: %w", name, err)
	}
	if pkg.Name == "" || pkg.Version == "" {
		return nil, fmt.Errorf("registry lookup %s: response has no name or version", name)
	}

	return &InstalledPackage{
		Name:         pkg.Name,
		Version:      pkg.Version,
		Checksum:     pkg.Checksum,
		Source:       r.absolute(pkg.DownloadURL),
		Description:  pkg.Description,
		Author:       pkg.Author,
		Size:         pkg.Size,
		Dependencies: pkg.Dependencies,
	}, nil
}

func (r *RemoteRegistry) client() *http.Client {
	if r.Client != nil {
		return r.Client
	}
	return http.DefaultClient
}

func (r *RemoteRegistry) absolute(download string) string {
	if download == "" || strings.HasPrefix(download, "http://") || strings.HasPrefix(download, "https://") {
		return download
	}
	return r.BaseURL + "/" + strings.TrimLeft(download, "/")
}

// ChainLookup tries each lookup in order and returns the first non-nil result.
// It lets lock resolution prefer installed packages, then the local index, then
// the remote registry.
func ChainLookup(lookups ...LookupPackage) LookupPackage {
	return func(name string) (*InstalledPackage, error) {
		for _, lookup := range lookups {
			if lookup == nil {
				continue
			}
			pkg, err := lookup(name)
			if err != nil {
				return nil, err
			}
			if pkg != nil {
				return pkg, nil
			}
		}
		return nil, nil
	}
}
