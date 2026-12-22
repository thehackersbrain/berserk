// Package aur looks packages up in the Arch User Repository. Building and
// installing them is left to paru.
package aur

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// RPC is the AUR's package info endpoint. A variable so tests can replace it.
var RPC = "https://aur.archlinux.org/rpc/v5/info"

var client = &http.Client{Timeout: 15 * time.Second}

// Package is what a user should see before trusting an AUR package.
type Package struct {
	Name         string  `json:"Name"`
	Version      string  `json:"Version"`
	Description  string  `json:"Description"`
	Maintainer   string  `json:"Maintainer"` // empty: orphaned
	Votes        int     `json:"NumVotes"`
	Popularity   float64 `json:"Popularity"`
	LastModified int64   `json:"LastModified"`
	OutOfDate    int64   `json:"OutOfDate"` // 0: not flagged
}

// URL is the package's page, where its PKGBUILD can be read.
func (p Package) URL() string { return "https://aur.archlinux.org/packages/" + url.PathEscape(p.Name) }

// Lookup returns the AUR packages with exactly these names, keyed by name.
// Names the AUR doesn't have are simply missing from the map.
func Lookup(names []string) (map[string]Package, error) {
	found := map[string]Package{}
	if len(names) == 0 {
		return found, nil
	}
	resp, err := client.Get(RPC + "?" + url.Values{"arg[]": names}.Encode())
	if err != nil {
		return nil, fmt.Errorf("asking the AUR: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("asking the AUR: HTTP %d", resp.StatusCode)
	}
	var body struct {
		Error   string    `json:"error"`
		Results []Package `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("reading the AUR's answer: %w", err)
	}
	if body.Error != "" {
		return nil, fmt.Errorf("asking the AUR: %s", body.Error)
	}
	for _, p := range body.Results {
		found[p.Name] = p
	}
	return found, nil
}
